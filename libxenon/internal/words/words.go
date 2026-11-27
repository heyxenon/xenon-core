// Package words is how Go tells the person something: by a word's key in
// shared/words/en.json and the values of its holes, so each app says it in
// the person's language.
package words

import "encoding/json"

// Word is a word from shared/words/en.json with its holes filled in, e.g.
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
