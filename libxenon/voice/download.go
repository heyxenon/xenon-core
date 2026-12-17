package voice

import (
	"context"
	"os"
	"path/filepath"

	"github.com/heyxenon/xenon-core/libxenon/thinking/local"
	"github.com/heyxenon/xenon-core/libxenon/thinking/local/device"
)

// Part is a file voice downloads: a file of a Hugging Face repo at a
// commit.
type Part struct {
	Repo, Commit string
	File
}

// LowEnd says whether this device hears with the smaller models.
func (c Config) LowEnd() bool {
	total := device.Total()
	return total > 0 && total < int64(c.LowEndGB)<<30
}

// Hearing is what hearing downloads: voice detection, speech to text, the
// voiceprints and the wake word, with the smaller speech to text and the
// cheaper wake detector on a low-end device.
func (c Config) Hearing(lowEnd bool) []Part {
	stt, wake, detector := c.SpeechToText.Model, c.Wake.Model, c.Wake.Detector
	if lowEnd {
		stt, detector = c.SpeechToText.LowEndModel, c.Wake.LowEndDetector
	}
	parts := append(append(c.VAD.Model.Parts(), stt.Parts()...), c.Owner.Model.Parts()...)
	return append(append(parts, wake.Parts()...), Part{wake.Repo, wake.Commit, detector})
}

// Parts are m's files, as voice downloads them.
func (m Model) Parts() []Part {
	parts := make([]Part, len(m.Files))
	for i, f := range m.Files {
		parts[i] = Part{m.Repo, m.Commit, f}
	}
	return parts
}

// Path is where p is kept in dir: <dir>/voice/<owner>/<repo>/<file>.
func (p Part) Path(dir string) string {
	return filepath.Join(dir, "voice", p.Repo, p.Name)
}

// hub is where the parts download from; a var so tests can serve them.
var hub = "https://huggingface.co"

// Get downloads into dir the parts that aren't there yet, saying how far
// along it is in percent as it goes. A file already there in full is kept:
// it was checked when it arrived.
func Get(ctx context.Context, dir string, parts []Part, progress func(percent int)) error {
	var total, got int64
	for _, p := range parts {
		total += p.Size
	}
	for _, p := range parts {
		if info, err := os.Stat(p.Path(dir)); err == nil && info.Size() == p.Size {
			got += p.Size
			continue
		}
		err := local.Get(ctx, hub+"/"+p.Repo+"/resolve/"+p.Commit+"/"+p.Name, p.SHA256, p.Path(dir), func(n int64) {
			before := got * 100 / total
			got += n
			if now := got * 100 / total; now != before {
				progress(int(now))
			}
		})
		if err != nil {
			return err
		}
	}
	return nil
}
