package thinking

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/ardanlabs/kronk/sdk/kronk/hf"
)

// Local is the provider for models that run on this device. Model.Name is a
// GGUF source on Hugging Face, e.g. "unsloth/Qwen3-0.6B-Q8_0".
const Local = "local"

// LocalSource is where a local model comes from: Model is a GGUF source on
// Hugging Face, downloaded into Dir, or a model added there from a file.
// llama.cpp is loaded from Libs, or downloaded for this machine if Libs is
// empty.
type LocalSource struct{ Dir, Libs, Model string }

// quant finds the quantization in a GGUF file name, e.g. "Q4_K_M" in
// "Q4_K_M/Qwen3-8B-Q4_K_M-00001-of-00002.gguf".
var quant = regexp.MustCompile(`(?i)[-.]((?:UD-)?(?:[IT]?Q\d|MXFP4|B?F16|F32)\w*)(?:-\d+-of-\d+)?\.gguf$`)

// SearchModels returns the Hugging Face repos with GGUF files that match
// query, most relevant first.
func SearchModels(ctx context.Context, query string) ([]string, error) {
	return hf.NewDefaultClient().SearchModels(ctx, "", query)
}

// Quants returns the quantizations in a Hugging Face repo as sources for
// LoadLocal, e.g. "unsloth/Qwen3.5-0.8B-GGUF:Q4_0".
func Quants(ctx context.Context, repo string) ([]string, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return nil, fmt.Errorf("%q is not an owner/name repo", repo)
	}
	meta, err := hf.NewDefaultClient().ModelMeta(ctx, owner, name, "")
	if err != nil {
		return nil, err
	}
	sources := []string{}
	for _, f := range meta.Siblings {
		m := quant.FindStringSubmatch(f)
		if m == nil || strings.Contains(strings.ToLower(f), "mmproj") { // mmproj: vision files
			continue
		}
		if s := repo + ":" + m[1]; !slices.Contains(sources, s) {
			sources = append(sources, s)
		}
	}
	return sources, nil
}
