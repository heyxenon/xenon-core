//go:build real

package voice

import (
	"os"
	"testing"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/thinking/local"
)

// TestPocketOnLlamaServer runs the natural voice on the llama-server in
// XENON_LLAMA (go test -tags real), downloading Pocket into XENON_VOICE, and
// logs its first sound and how fast it speaks. The sound goes nowhere.
func TestPocketOnLlamaServer(t *testing.T) {
	dir, folder := os.Getenv("XENON_VOICE"), os.Getenv("XENON_LLAMA")
	if dir == "" || folder == "" {
		t.Skip("XENON_VOICE and XENON_LLAMA name no folders")
	}
	var c struct {
		Voice    Config
		Thinking struct{ Local local.Config }
	}
	jsonc(t, &c)
	pocket := c.Voice.NaturalVoice.Model.Parts()
	if err := Get(t.Context(), dir, pocket, func(int) {}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	files := local.Files{Model: pocket[0].Path(dir), Picture: pocket[1].Path(dir)}
	server, err := local.StartVoice(t.Context(), files, c.Voice.NaturalVoice.Voice, local.Settings{Folder: folder, Dir: t.TempDir(), Config: c.Thinking.Local})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("the voice's llama-server loaded in %v", time.Since(start).Round(time.Millisecond))
	for _, text := range []string{"Hi.", "Sure, the weather in Paris is sunny and warm today.", "Tomorrow brings rain in the afternoon."} {
		start := time.Now()
		var first time.Duration
		var samples int
		if err := Say(t.Context(), server.Client(), text, func(pcm []byte) {
			if first == 0 {
				first = time.Since(start)
			}
			samples += len(pcm) / 4
		}); err != nil {
			t.Fatal(err)
		}
		took := time.Since(start)
		spoken := time.Duration(samples) * time.Second / SpeechRate
		t.Logf("%q: first sound after %v, %v of speech in %v (RTF %.2f)", text, first.Round(time.Millisecond), spoken.Round(time.Millisecond), took.Round(time.Millisecond), took.Seconds()/spoken.Seconds())
		if samples == 0 {
			t.Fatal("no sound")
		}
	}
}
