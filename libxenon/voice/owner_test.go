package voice

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/heyxenon/xenon-core/libxenon/internal/sound"
)

// A voice is as alike as the closest print, or the prints' average, with
// each print counted the same however loud.
func TestAlike(t *testing.T) {
	o := Owner{Phrase: [][]float32{{1, 0}, {0, 10}, {1, 0}}}
	for _, c := range []struct {
		voice []float32
		want  float32
	}{{[]float32{0, 1}, 1}, {[]float32{2, 1}, 1}, {[]float32{-1, 0}, 0}} {
		if _, got := o.Woke(c.voice); got < c.want-0.001 || got > c.want+0.001 {
			t.Errorf("%v is %.3f alike, want %.3f", c.voice, got, c.want)
		}
	}
}

// TestOwnerTellsVoicesApart teaches each speaker in XENON_OWNERS, a folder
// of 16 kHz .wav per speaker (LibriSpeech test-clean and dev-clean, 8 s or
// longer), as teaching does: "Hey xenon" as 2 s of the first recordings,
// then the sentences as 5 s of the next. The rest of each speaker's
// recordings are wakes (2 s) and asks (6 s, the wake and what was said
// after), checked against every speaker, and it logs how often another
// speaker passes and the same one fails.
func TestOwnerTellsVoicesApart(t *testing.T) {
	dir := os.Getenv("XENON_OWNERS")
	if dir == "" {
		t.Skip("XENON_OWNERS names no folder of speakers")
	}
	e, c := openEars(t, false), config(t).Owner
	type speaker struct {
		owner       Owner
		wakes, asks [][]float32
	}
	var speakers []speaker
	folders, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, folder := range folders {
		files, _ := filepath.Glob(filepath.Join(folder, "*.wav"))
		s := speaker{owner: NewOwner(c)}
		for _, file := range files {
			pcm, err := sound.Read(file, Rate)
			if err != nil || len(pcm) < 7*Rate {
				continue
			}
			if s.owner.Taught() {
				s.wakes = append(s.wakes, e.Voice(pcm[Rate:3*Rate]))
				s.asks = append(s.asks, e.Voice(pcm[Rate:7*Rate]))
			} else if s.owner.Reading() > 0 {
				s.owner.Learn(e.Voice(pcm[Rate:6*Rate]), true)
			} else {
				s.owner.Learn(e.Voice(pcm[Rate:3*Rate]), false)
			}
		}
		if s.owner.Taught() && len(s.wakes) > 0 {
			speakers = append(speakers, s)
		}
	}
	check := func(name string, at float32, owns func(Owner, []float32) (bool, float32), voices func(speaker) [][]float32) {
		var same, other []float32
		for i, owner := range speakers {
			for j, s := range speakers {
				for _, v := range voices(s) {
					if _, alike := owns(owner.owner, v); i == j {
						same = append(same, alike)
					} else {
						other = append(other, alike)
					}
				}
			}
		}
		pass := func(xs []float32, at float32) float64 {
			n := 0
			for _, x := range xs {
				if x >= at {
					n++
				}
			}
			return 100 * float64(n) / float64(len(xs))
		}
		slices.Sort(same)
		fails2, fails5 := same[len(same)*2/100], same[len(same)*5/100]
		t.Logf("%s: %d of the owner, %d of others; at %.3f others pass %.1f%%, the owner fails %.1f%%; the owner failing 2%% (%.3f): others pass %.1f%%; 5%% (%.3f): %.1f%%",
			name, len(same), len(other), at, pass(other, at), 100-pass(same, at), fails2, pass(other, fails2), fails5, pass(other, fails5))
	}
	t.Logf("%d speakers", len(speakers))
	check("wake", c.WakeAt, Owner.Woke, func(s speaker) [][]float32 { return s.wakes })
	check("ask", c.AskAt, Owner.Asked, func(s speaker) [][]float32 { return s.asks })
}
