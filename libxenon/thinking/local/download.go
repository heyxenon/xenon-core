package local

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
)

const hub = "https://huggingface.co"

// quant finds the quantization in a GGUF file name, e.g. "Q4_K_M" in
// "Q4_K_M/Qwen3-8B-Q4_K_M-00001-of-00002.gguf".
var quant = regexp.MustCompile(`(?i)[-.]((?:UD-)?(?:[IT]?Q\d|MXFP4|B?F16|F32)\w*)(?:-\d+-of-\d+)?\.gguf$`)

// Files are a model's files on this device. Model is the model, or its first
// part when it comes in parts. Picture is the file it reads pictures with, if
// it reads pictures.
type Files struct {
	Model, Picture string
}

// file is a file in a Hugging Face repo, with the SHA-256 Hugging Face
// keeps for large files.
type file struct {
	Name string `json:"rfilename"`
	Size int64  `json:"size"`
	LFS  struct {
		SHA256 string `json:"sha256"`
	} `json:"lfs"`
}

// Download downloads the model named name, e.g. "unsloth/Qwen3.5-0.8B-GGUF:Q4_0",
// into dir once, saying how far along it is in percent as it goes.
// Cancelling ctx stops it; what it already has is kept for the next try.
// It fails with a word, but for ctx's own error.
func Download(ctx context.Context, dir, name string, progress func(percent int)) (Files, error) {
	files, err := download(ctx, dir, name, progress)
	var said *words.Word
	if err != nil && ctx.Err() == nil && !errors.As(err, &said) {
		err = &words.Word{Key: "model.download_failed", Args: words.Args{"why": err.Error()}}
	}
	return files, err
}

// Folder is where Download keeps name (repo:QUANT), or "" when a part could escape localmodels.
func Folder(dir, name string) string {
	repo, quant, _ := strings.Cut(name, ":")
	in := filepath.Join(repo, quant)
	raw := filepath.FromSlash(repo) + string(filepath.Separator) + quant
	if repo == "" || quant == "" || strings.ContainsAny(quant, `/\`) || in != raw || !filepath.IsLocal(in) {
		return ""
	}
	return filepath.Join(dir, "localmodels", in)
}

func download(ctx context.Context, dir, name string, progress func(percent int)) (Files, error) {
	done := Folder(dir, name)
	if done == "" {
		return Files{}, &words.Word{Key: "model.not_on_hf", Args: words.Args{"model": name}}
	}
	repo, q, _ := strings.Cut(name, ":")
	if _, err := os.Stat(done); err == nil {
		return filesIn(done)
	}
	all, err := repoFiles(ctx, repo)
	if err != nil {
		return Files{}, err
	}
	var want, pictures []file
	for _, f := range all {
		switch m := quant.FindStringSubmatch(f.Name); {
		case isPicture(f.Name) && strings.HasSuffix(f.Name, ".gguf"):
			pictures = append(pictures, f)
		case m != nil && strings.EqualFold(m[1], q):
			want = append(want, f)
		}
	}
	if len(want) == 0 {
		return Files{}, &words.Word{Key: "model.no_quant", Args: words.Args{"repo": repo, "quant": q}}
	}
	if len(pictures) > 0 {
		// F16 reads pictures as well as the larger F32, and runs on every chip, as BF16 doesn't.
		i := slices.IndexFunc(pictures, func(f file) bool { return strings.Contains(strings.ToUpper(f.Name), "-F16") })
		want = append(want, pictures[max(i, 0)])
	}
	var total, got int64
	for _, f := range want {
		total += f.Size
	}
	part := done + ".part"
	for _, f := range want {
		if err := fetch(ctx, repo, f, part, func(n int64) {
			before := got * 100 / max(total, 1)
			got += n
			if now := got * 100 / max(total, 1); now != before {
				progress(int(now))
			}
		}); err != nil {
			return Files{}, err
		}
	}
	if err := os.Rename(part, done); err != nil {
		return Files{}, err
	}
	return filesIn(done)
}

func isPicture(name string) bool {
	return strings.Contains(strings.ToLower(name), "mmproj")
}

// filesIn finds a downloaded model's files in dir.
func filesIn(dir string) (Files, error) {
	var f Files
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		switch {
		case err != nil || !strings.HasSuffix(path, ".gguf"):
		case isPicture(path):
			f.Picture = path
		case f.Model == "": // WalkDir goes in name order, so this is part 1
			f.Model = path
		}
		return err
	})
	if err == nil && f.Model == "" {
		err = &words.Word{Key: "model.no_files"}
	}
	return f, err
}

// fetch downloads f from repo into dir, calling read with each block's size,
// and keeps it only if its SHA-256 is the one Hugging Face has. A file
// already there in full is kept: it was checked when it arrived.
func fetch(ctx context.Context, repo string, f file, dir string, read func(int64)) error {
	path := filepath.Join(dir, f.Name)
	if info, err := os.Stat(path); err == nil && info.Size() == f.Size {
		read(f.Size)
		return nil
	}
	return Get(ctx, hub+"/"+repo+"/resolve/main/"+f.Name, f.LFS.SHA256, path, read)
}

// Get downloads url into path, calling read with each block's size, and
// keeps it only if its SHA-256 is sum, when sum is given. It writes to a
// ".part" file first, so a download cut short is never taken for the file.
func Get(ctx context.Context, url, sum, path string, read func(int64)) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	resp, err := get(ctx, url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	out, err := os.Create(path + ".part")
	if err != nil {
		return err
	}
	hash := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, hash), io.TeeReader(resp.Body, counter(read)))
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil && sum != "" && hex.EncodeToString(hash.Sum(nil)) != sum {
		os.Remove(path + ".part")
		err = &words.Word{Key: "model.damaged", Args: words.Args{"file": filepath.Base(path)}}
	}
	if err != nil {
		os.Remove(path + ".part") // a retry writes it whole again, so a cut one only takes the space
		return err
	}
	return os.Rename(path+".part", path)
}

type counter func(int64)

func (c counter) Write(p []byte) (int, error) {
	c(int64(len(p)))
	return len(p), nil
}

func get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, errors.New(resp.Status)
	}
	return resp, nil
}

func getJSON(ctx context.Context, url string, v any) error {
	resp, err := get(ctx, url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(v)
}

func repoFiles(ctx context.Context, repo string) ([]file, error) {
	var meta struct{ Siblings []file }
	err := getJSON(ctx, hub+"/api/models/"+repo+"?blobs=true", &meta)
	return meta.Siblings, err
}

// SearchModels returns the Hugging Face repos with GGUF files that match
// query, most downloaded first.
func SearchModels(ctx context.Context, query string) ([]string, error) {
	var found []struct{ ID string }
	if err := getJSON(ctx, hub+"/api/models?filter=gguf&sort=downloads&direction=-1&limit=50&search="+url.QueryEscape(query), &found); err != nil {
		return nil, err
	}
	repos := []string{}
	for _, r := range found {
		repos = append(repos, r.ID)
	}
	return repos, nil
}

// Quants returns the quantizations in a Hugging Face repo as model names
// for Download, e.g. "unsloth/Qwen3.5-0.8B-GGUF:Q4_0".
func Quants(ctx context.Context, repo string) ([]string, error) {
	if !strings.Contains(repo, "/") {
		return nil, fmt.Errorf("%q is not an owner/name repo", repo)
	}
	all, err := repoFiles(ctx, repo)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, f := range all {
		m := quant.FindStringSubmatch(f.Name)
		if m == nil || isPicture(f.Name) {
			continue
		}
		if name := repo + ":" + m[1]; !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names, nil
}
