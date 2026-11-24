package thinking

import "testing"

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
