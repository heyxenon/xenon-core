package thinking

import (
	"io"
	"net/http"
	"testing"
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

// A request through inProcess reaches the handler in this process, and the
// answer streams back with the handler's status and headers.
func TestInProcess(t *testing.T) {
	client := &http.Client{Transport: inProcess(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusAccepted)
		io.WriteString(w, "data: one\n")
		w.(http.Flusher).Flush()
		io.WriteString(w, "data: "+r.URL.Path+"\n")
	})}
	resp, err := client.Get("http://local/v1/chat/completions")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusAccepted || resp.Header.Get("Content-Type") != "text/event-stream" || string(body) != "data: one\ndata: /v1/chat/completions\n" {
		t.Errorf("got %d %v %q", resp.StatusCode, resp.Header, body)
	}
}
