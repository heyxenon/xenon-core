package bind

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/heyxenon/xenon-core/libxenon/bind/bindtest"
	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/thinking"
)

func lists(models string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if models == "" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		_, _ = w.Write([]byte(`{"data":[` + models + `]}`))
	}))
}

func wordOf(err error) string {
	var w *words.Word
	if errors.As(err, &w) {
		return w.Key
	}
	return ""
}

func TestAddAndRemoveEndpoint(t *testing.T) {
	server := lists(`{"id":"qwen"},{"id":"llama"}`)
	defer server.Close()
	x := &Xenon{host: &bindtest.Host{}, dir: t.TempDir(), ctx: context.Background()}

	body := `{"name":"Mine","url":"` + server.URL + `","protocol":"openai","key":"k1"`
	if _, err := x.addEndpoint(body + `,"model":"gpt"}`); wordOf(err) != "model.endpoint_no_model" {
		t.Fatalf("a model the server doesn't list: %v", err)
	}
	if got, err := x.addEndpoint(body + `}`); err != nil || got != `{"model":"qwen","name":"Mine","provider":"endpoint:Mine"}` {
		t.Fatalf("with no model, the first listed: %q %v", got, err)
	}
	if key, _ := x.host.Secret("endpoint:Mine"); key != "k1" {
		t.Errorf("key kept as %q", key)
	}
	sources := x.sourceList()
	if len(sources) != 1 || sources[0].Kind != "endpoint" || sources[0].Model != "qwen" {
		t.Fatalf("sources: %+v", sources)
	}
	if _, err := x.removeSource(`{"id":"endpoint:Mine"}`); err != nil {
		t.Fatal(err)
	}
	if key, _ := x.host.Secret("endpoint:Mine"); key != "" || len(x.sourceList()) != 0 {
		t.Errorf("removed endpoint left its key %q or its row", key)
	}
}

func TestEndpointWithoutModelList(t *testing.T) {
	server := lists("")
	defer server.Close()
	x := &Xenon{host: &bindtest.Host{}, dir: t.TempDir(), ctx: context.Background()}
	form := `{"url":"` + server.URL + `","protocol":"openai"`
	if _, err := x.addEndpoint(form + `}`); wordOf(err) != "model.endpoint_needs_model" {
		t.Errorf("no list and no model: %v", err)
	}
	if _, err := x.addEndpoint(form + `,"model":"typed"}`); err != nil {
		t.Errorf("a typed model: %v", err)
	}
	if got := x.endpoints(); len(got) != 1 || got[0].Name == "" {
		t.Errorf("the name should come from the URL: %+v", got)
	}
}

func TestCheckEndpoint(t *testing.T) {
	for url, want := range map[string]string{"localhost:11434": "model.endpoint_url", "ftp://x/v1": "model.endpoint_url", "http://localhost:1/v1": ""} {
		f := endpointForm{Endpoint: thinking.Endpoint{URL: url, Protocol: "openai"}}
		if got := wordOf(checkEndpoint(&f)); got != want {
			t.Errorf("%s: %q, want %q", url, got, want)
		}
	}
}
