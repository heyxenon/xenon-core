package voice

import "math"

// Owner is how the owner's voice sounds, as teaching heard it: "Hey xenon"
// said Phrases times, then Sentences read out, each a voiceprint
// (Ears.Voice). It checks a voice twice:
//
//	wake   "Hey xenon", ~2 s        vs the phrases                at WakeAt
//	ask    the phrase and the turn  vs the phrases and sentences  at AskAt
//
// A voiceprint of 2 s tells voices apart poorly, so the wake check is
// lenient; the turn's few seconds more decide before anything is asked.
type Owner struct {
	Phrase   [][]float32 `json:"phrase"`
	Sentence [][]float32 `json:"sentence"`

	c OwnerConfig
}

// NewOwner is nobody taught yet, to be taught and checked as c says.
func NewOwner(c OwnerConfig) Owner { return Owner{c: c} }

// Taught says whether teaching heard all of the owner's voice.
func (o Owner) Taught() bool {
	return len(o.Phrase) >= o.c.Phrases && len(o.Sentence) >= o.c.Sentences
}

// Reading is the sentence the owner reads out next, from 1, once the
// phrases are taught; 0 for none.
func (o Owner) Reading() int {
	if len(o.Phrase) < o.c.Phrases || len(o.Sentence) >= o.c.Sentences {
		return 0
	}
	return len(o.Sentence) + 1
}

// Learn keeps a take of the owner's voice while teaching wants it: a
// "Hey xenon" until the phrases are taught, then a sentence read out. It
// says whether it kept it; sound too short for a voiceprint isn't.
func (o *Owner) Learn(take []float32, sentence bool) bool {
	switch {
	case len(take) == 0:
		return false
	case sentence && o.Reading() > 0:
		o.Sentence = append(o.Sentence, take)
	case !sentence && len(o.Phrase) < o.c.Phrases:
		o.Phrase = append(o.Phrase, take)
	default:
		return false
	}
	return true
}

// Woke says whether a wake phrase's voiceprint is the owner's, and how
// alike.
func (o Owner) Woke(voice []float32) (bool, float32) {
	alike := alike(voice, o.Phrase)
	return alike >= o.c.WakeAt, alike
}

// Asked says whether a turn's voiceprint, its wake phrase and what was
// said, is the owner's, and how alike.
func (o Owner) Asked(voice []float32) (bool, float32) {
	alike := alike(voice, append(o.Phrase[:len(o.Phrase):len(o.Phrase)], o.Sentence...))
	return alike >= o.c.AskAt, alike
}

// alike is how alike voice is to the closest of prints, or to their
// average, each print counted the same however loud or long.
func alike(voice []float32, prints [][]float32) float32 {
	if len(prints) == 0 {
		return 0
	}
	best := float32(-1)
	average := make([]float32, len(prints[0]))
	for _, p := range prints {
		best = max(best, cosine(voice, p))
		var size float64
		for _, x := range p {
			size += float64(x * x)
		}
		for i := range min(len(p), len(average)) {
			average[i] += p[i] / float32(math.Sqrt(size))
		}
	}
	return max(best, cosine(voice, average))
}

func cosine(a, b []float32) float32 {
	var ab, aa, bb float64
	for i := range min(len(a), len(b)) {
		ab, aa, bb = ab+float64(a[i]*b[i]), aa+float64(a[i]*a[i]), bb+float64(b[i]*b[i])
	}
	if aa == 0 || bb == 0 {
		return 0
	}
	return float32(ab / math.Sqrt(aa*bb))
}
