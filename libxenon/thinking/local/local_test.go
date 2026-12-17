package local

import (
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/thinking/local/device"
)

func TestQuant(t *testing.T) {
	for name, want := range map[string]string{
		"Qwen3.5-0.8B-Q4_0.gguf":                            "Q4_0",
		"Qwen3.5-0.8B-UD-Q4_K_XL.gguf":                      "UD-Q4_K_XL",
		"Qwen3.5-0.8B-IQ4_NL.gguf":                          "IQ4_NL",
		"Qwen3.5-0.8B-BF16.gguf":                            "BF16",
		"Q4_K_M/Qwen3-235B-A22B-Q4_K_M-00001-of-00003.gguf": "Q4_K_M",
		"Llama-3.2-1B-Instruct.Q8_0.gguf":                   "Q8_0",
		"gpt-oss-20b-MXFP4.gguf":                            "MXFP4",
		"Qwen3-Coder-30B-A3B-Instruct-q5_k_m.gguf":          "q5_k_m",
		"model.gguf":                                        "",
		"imatrix_unsloth.gguf_file":                         "",
	} {
		var got string
		if m := quant.FindStringSubmatch(name); m != nil {
			got = m[1]
		}
		if got != want {
			t.Errorf("quant in %s = %q, want %q", name, got, want)
		}
	}
}

func TestFolder(t *testing.T) {
	want := filepath.Join("d", "localmodels", "unsloth", "Qwen3.5-0.8B-GGUF", "Q4_0")
	if got := Folder("d", "unsloth/Qwen3.5-0.8B-GGUF:Q4_0"); got != want {
		t.Errorf("Folder of a good name = %q, want %q", got, want)
	}
	for _, name := range []string{"x:..", "unsloth:", ":Q4_0", "a/b:../../c", "../a:Q4_0", "a:b/c", "no-quant"} {
		if got := Folder("d", name); got != "" {
			t.Errorf("Folder(%q) = %q, want it refused", name, got)
		}
	}
}

// TestMain runs standIn in place of the tests when XENON_STAND_IN is set, so
// a test can run this binary as llama-server.
func TestMain(m *testing.M) {
	if dir := os.Getenv("XENON_STAND_IN"); dir != "" {
		standIn(dir, os.Args[1:])
		return
	}
	os.Exit(m.Run())
}

// standIn is a stand-in llama-server. It lists the chips in dir's "list",
// and hangs when that file is missing, as with a stuck GPU driver. It writes
// the chip it runs on into dir's "device", "" for llama-server's own pick,
// and never answers on that pick.
func standIn(dir string, args []string) {
	if slices.Contains(args, "--list-devices") {
		listed, err := os.ReadFile(filepath.Join(dir, "list"))
		if err != nil {
			time.Sleep(time.Hour)
		}
		os.Stdout.Write(append([]byte("Available devices:\n"), listed...))
		return
	}
	value := func(name string) string {
		if i := slices.Index(args, name); i >= 0 && i+1 < len(args) {
			return args[i+1]
		}
		return ""
	}
	device := value("--device")
	_ = os.WriteFile(filepath.Join(dir, "device"), []byte(device), 0o600)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(http.ResponseWriter, *http.Request) {
		if device == "" {
			time.Sleep(time.Hour)
		}
	})
	mux.HandleFunc("GET /props", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"default_generation_settings":{"n_ctx":4096}}`)
	})
	if ln, err := net.Listen("unix", value("--host")); err == nil {
		_ = http.Serve(ln, mux)
	}
}

// asLlamaServer puts this test binary in folder as its llama-server, which
// runs standIn.
func asLlamaServer(t *testing.T, folder string) {
	t.Helper()
	name := "llama-server"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	self, err := os.Executable()
	if err == nil {
		var b []byte
		if b, err = os.ReadFile(self); err == nil {
			err = os.WriteFile(filepath.Join(folder, name), b, 0o700)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
}

// startOn starts a model on the stand-in in dir, with folder as the app's,
// and says which chip it runs on and how long that took.
func startOn(t *testing.T, dir, folder string) (string, time.Duration) {
	began := time.Now()
	server, err := Start(t.Context(), Files{Model: filepath.Join(dir, "stand-in.gguf")}, Settings{Folder: folder, Dir: dir, Config: limits})
	if err != nil {
		t.Fatal(err)
	}
	took := time.Since(began)
	server.Close()
	device, _ := os.ReadFile(filepath.Join(dir, "device"))
	return string(device), took
}

// gpu is a chip as llama-server lists it.
const gpu = "  GPU0: stand-in (100 MiB, 90 MiB free)\n"

// standInWith is the stand-in's folder and the app's, the stand-in listing
// list as its chips, or hanging when list is "".
func standInWith(t *testing.T, list string) (dir, folder string) {
	dir, folder = t.TempDir(), t.TempDir()
	asLlamaServer(t, folder)
	if list != "" {
		_ = os.WriteFile(filepath.Join(dir, "list"), []byte(list), 0o600)
	}
	t.Setenv("XENON_STAND_IN", dir)
	return dir, folder
}

// limits are what startOn starts with: xenon.jsonc's, unless a test shortens a timeout.
var limits = Config{Slots: 1, Checkpoints: 4, PhoneWindow: 32768, PictureTokens: 1024,
	HealthPollSeconds: 0.1, ListTimeoutSeconds: 10, StartTimeoutSeconds: 180,
	Device: device.Config{MarginMB: 256, NPURoomMB: 1024, BackgroundCores: 3}}

// shorter sets a timeout of limits to seconds for this test, and returns it.
func shorter(t *testing.T, limit *float64, s float64) time.Duration {
	was := *limit
	*limit = s
	t.Cleanup(func() { *limit = was })
	return seconds(s)
}

// Listing the chips that hangs is given up after its timeout, and the CPU
// runs the model.
func TestListHangs(t *testing.T) {
	listTimeout := shorter(t, &limits.ListTimeoutSeconds, 0.2)
	dir, folder := standInWith(t, "")
	if device, took := startOn(t, dir, folder); device != "none" || took < listTimeout {
		t.Errorf("ran on %q after %v, want the CPU after %v", device, took, listTimeout)
	}
}

// With no chip listed, as on an A33, the CPU runs the model at once.
func TestNoChip(t *testing.T) {
	startTimeout := shorter(t, &limits.StartTimeoutSeconds, 2)
	dir, folder := standInWith(t, "  (none)\n")
	if device, took := startOn(t, dir, folder); device != "none" || took >= startTimeout {
		t.Errorf("ran on %q after %v, want the CPU at once", device, took)
	}
}

// A chip that never answers is given up after its start timeout, and the CPU runs
// the model.
func TestGPUNeverAnswers(t *testing.T) {
	startTimeout := shorter(t, &limits.StartTimeoutSeconds, 2)
	dir, folder := standInWith(t, gpu)
	if device, took := startOn(t, dir, folder); device != "none" || took < startTimeout {
		t.Errorf("ran on %q after %v, want the CPU after %v", device, took, startTimeout)
	}
}

// The chip a model loaded on is tried first at the next start, until
// llama-server is a new one.
func TestChipKept(t *testing.T) {
	startTimeout := shorter(t, &limits.StartTimeoutSeconds, 2)
	dir, folder := standInWith(t, gpu)

	if device, took := startOn(t, dir, folder); device != "none" || took < startTimeout {
		t.Fatalf("the first start ran on %q after %v, want the CPU after the GPU's %v", device, took, startTimeout)
	}
	os.Remove(filepath.Join(dir, "list")) // asking for the chips now hangs
	if device, took := startOn(t, dir, folder); device != "none" || took >= startTimeout {
		t.Errorf("the next start ran on %q after %v, want the CPU at once, unasked", device, took)
	}
	_ = os.WriteFile(filepath.Join(dir, "list"), []byte(gpu), 0o600)
	time.Sleep(10 * time.Millisecond)
	asLlamaServer(t, folder) // an app update
	if device, took := startOn(t, dir, folder); device != "none" || took < startTimeout {
		t.Errorf("after an update it ran on %q after %v, want the CPU after trying the GPU again", device, took)
	}
}
