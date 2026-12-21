package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// englishFile is where libxenon reads English from. It is checked in, since
// libxenon's module can't embed common/ and its checks don't run generate.
const englishFile = "libxenon/internal/words/english.go"

// englishWord is a word's English text, its holes written {name}.
type englishWord struct{ Key, Text string }

// englishGo writes English as Go source, a plural in its other form.
func englishGo(english []Word) ([]byte, error) {
	var words []englishWord
	for _, word := range english {
		var text strings.Builder
		other := slices.IndexFunc(word.Forms, func(f Form) bool { return f.Category == "other" })
		for _, piece := range word.Forms[other].Pieces {
			if piece.Hole != "" {
				text.WriteString("{" + piece.Hole + "}")
			} else {
				text.WriteString(piece.Text)
			}
		}
		words = append(words, englishWord{word.Key, text.String()})
	}
	var b bytes.Buffer
	err := templates.ExecuteTemplate(&b, "words.go.tmpl", words)
	return b.Bytes(), err
}

// writeEnglish keeps englishFile current.
func writeEnglish(root string, english []Word) error {
	source, err := englishGo(english)
	if err != nil {
		return err
	}
	path := filepath.Join(root, englishFile)
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, source) {
		return nil
	}
	return os.WriteFile(path, source, 0o644)
}
