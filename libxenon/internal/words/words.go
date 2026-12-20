// Package words is how Go tells the person something: by a word's key in
// common/words/en.json and the values of its holes, so each app says it in
// the person's language.
package words

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Word is a word from common/words/en.json with its holes filled in, e.g.
// {"word":"chat.offline","args":{"device":"mac"}}, or {} for nothing to say.
type Word struct {
	Key  string `json:"word,omitempty"`
	Args Args   `json:"args,omitempty"`
}

// Args are the values of a word's holes, by the holes' names.
type Args map[string]any

// Error is the Word as JSON, so a call or a device that fails with it hands
// the app the word, not English.
func (w *Word) Error() string {
	body, _ := json.Marshal(w)
	return string(body)
}

// Of reads text as a Word, such as another device's error, or returns nil
// when text isn't one.
func Of(text string) *Word {
	var w Word
	if json.Unmarshal([]byte(text), &w) != nil || w.Key == "" {
		return nil
	}
	return &w
}

// OfResult is the failure a tool result carries: its Word when the tool kept
// one beside its English text, else the text.
func OfResult(structured any, text string) error {
	if body, err := json.Marshal(structured); err == nil {
		if w := Of(string(body)); w != nil {
			return w
		}
	}
	return errors.New(text)
}

// English is the word as a sentence for a model or a caller that reads no
// word keys, or its Error() when English has no such word.
func (w *Word) English() string {
	i := slices.IndexFunc(english, func(e [2]string) bool { return e[0] == w.Key })
	if i < 0 {
		return w.Error()
	}
	var holes []string
	for name, value := range w.Args {
		holes = append(holes, "{"+name+"}", fmt.Sprint(value))
	}
	return strings.NewReplacer(holes...).Replace(english[i][1])
}
