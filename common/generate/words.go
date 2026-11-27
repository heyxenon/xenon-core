package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Word is one entry of common/words, parsed from its ICU MessageFormat text.
type Word struct {
	Key   string // where it sits in the file, such as "chat.send"
	Count string // the number a plural varies by, such as "count"; empty for a word that isn't plural
	Forms []Form // the text: one form, or one per plural category
}

// Form is a word's text for one plural category, or "other" for a word that isn't plural.
type Form struct {
	Category string
	Pieces   []Piece
}

// Piece is a run of text, or a hole the app fills in.
type Piece struct {
	Text string // the text, when Hole is empty
	Hole string // the hole's name; a plural's # is its count's name
}

// Language is the words in one language.
type Language struct {
	Tag   string // its BCP 47 tag, such as "de" or "pt-BR"
	Words map[string]Word
}

// Words are English, the source, and its translations.
type Words struct {
	English      []Word     // in en.json's order
	Translations []Language // by tag
}

// pseudoTag is the pseudo-language's tag, the one Android uses for its own.
const pseudoTag = "en-XA"

var (
	pluralStart     = regexp.MustCompile(`^\{\s*(\w+)\s*,\s*plural\s*,`)
	holeName        = regexp.MustCompile(`^\w+$`)
	pluralCategory  = []string{"zero", "one", "two", "few", "many", "other"}
	translationFile = regexp.MustCompile(`^[a-z]{2,3}(-[A-Za-z0-9]+)*\.json$`)
)

// readWords reads en.json and a <tag>.json for each translation from common/words.
func readWords(root string) (Words, error) {
	folder := filepath.Join(root, "common/words")
	var words Words
	english, err := readLanguage(filepath.Join(folder, "en.json"))
	if err != nil {
		return words, err
	}
	words.English = english
	byKey := asLanguage("en", english).Words

	files, err := os.ReadDir(folder)
	if err != nil {
		return words, err
	}
	for _, file := range files {
		name := file.Name()
		if name == "en.json" || !translationFile.MatchString(name) {
			continue
		}
		translated, err := readLanguage(filepath.Join(folder, name))
		if err != nil {
			return words, err
		}
		language := Language{Tag: strings.TrimSuffix(name, ".json"), Words: map[string]Word{}}
		for _, word := range translated {
			if err := matches(word, byKey); err != nil {
				return words, fmt.Errorf("common/words/%s: %w", name, err)
			}
			language.Words[word.Key] = word
		}
		words.Translations = append(words.Translations, language)
	}
	return words, nil
}

// asLanguage keys words by their keys, so English can be written out like a translation.
func asLanguage(tag string, words []Word) Language {
	language := Language{Tag: tag, Words: map[string]Word{}}
	for _, word := range words {
		language.Words[word.Key] = word
	}
	return language
}

func readLanguage(file string) ([]Word, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var groups Ordered[Ordered[string]]
	if err := json.Unmarshal(data, &groups); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(file), err)
	}
	var words []Word
	for _, group := range groups {
		for _, entry := range group.Value {
			if entry.Value == "" {
				continue // Weblate writes a word it hasn't translated yet as empty
			}
			word, err := parse(group.Name+"."+entry.Name, entry.Value)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", filepath.Base(file), err)
			}
			words = append(words, word)
		}
	}
	return words, nil
}

// matches checks that a translation fills in the same holes as English, so the apps can format it.
func matches(word Word, english map[string]Word) error {
	source, ok := english[word.Key]
	switch {
	case !ok:
		return fmt.Errorf("%s isn't in en.json", word.Key)
	case (word.Count == "") != (source.Count == ""):
		return fmt.Errorf("%s must be a plural exactly when English's is", word.Key)
	}
	holes, want := word.Holes(), source.Holes()
	slices.Sort(holes)
	slices.Sort(want)
	if !slices.Equal(holes, want) {
		return fmt.Errorf("%s fills in %s, but English fills in %s", word.Key, holeList(holes), holeList(want))
	}
	return nil
}

func holeList(holes []string) string {
	if len(holes) == 0 {
		return "nothing"
	}
	return "{" + strings.Join(holes, "}, {") + "}"
}

func parse(key, text string) (Word, error) {
	word := Word{Key: key}
	start := pluralStart.FindStringSubmatchIndex(text)
	if start == nil {
		pieces, err := piecesOf(text, "")
		if err != nil {
			return word, fmt.Errorf("%s: %w", key, err)
		}
		word.Forms = []Form{{Category: "other", Pieces: pieces}}
		return word, nil
	}
	if !strings.HasSuffix(text, "}") {
		return word, fmt.Errorf("%s: a plural must be the whole text", key)
	}
	word.Count = text[start[2]:start[3]]
	rest := strings.TrimSpace(text[start[1] : len(text)-1])
	for rest != "" {
		open := strings.IndexByte(rest, '{')
		end := closing(rest, open)
		if open < 0 || end < 0 {
			return word, fmt.Errorf("%s: each plural form is a category and its text in braces, such as one {# tool}", key)
		}
		category := strings.TrimSpace(rest[:open])
		if !slices.Contains(pluralCategory, category) {
			return word, fmt.Errorf("%s: %q isn't a plural category; use zero, one, two, few, many or other", key, category)
		}
		pieces, err := piecesOf(rest[open+1:end], word.Count)
		if err != nil {
			return word, fmt.Errorf("%s: %w", key, err)
		}
		word.Forms = append(word.Forms, Form{Category: category, Pieces: pieces})
		rest = strings.TrimSpace(rest[end+1:])
	}
	if !slices.ContainsFunc(word.Forms, func(f Form) bool { return f.Category == "other" }) {
		return word, fmt.Errorf("%s: a plural needs an other form", key)
	}
	return word, nil
}

// closing returns the index of the brace that closes the one at open, or -1.
func closing(text string, open int) int {
	if open < 0 {
		return -1
	}
	depth := 0
	for i := open; i < len(text); i++ {
		switch text[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// piecesOf splits text into runs of text and holes, reading # as the count.
func piecesOf(text, count string) ([]Piece, error) {
	var pieces []Piece
	var run strings.Builder
	flush := func() {
		if run.Len() > 0 {
			pieces = append(pieces, Piece{Text: run.String()})
			run.Reset()
		}
	}
	for i := 0; i < len(text); i++ {
		switch {
		case text[i] == '{':
			end := strings.IndexByte(text[i:], '}')
			if end < 0 || !holeName.MatchString(text[i+1:i+end]) {
				return nil, errors.New("a hole is a name in braces, such as {device}, and the text may hold no other braces")
			}
			flush()
			pieces = append(pieces, Piece{Hole: text[i+1 : i+end]})
			i += end
		case text[i] == '}':
			return nil, errors.New("a } closes no hole")
		case text[i] == '#' && count != "":
			flush()
			pieces = append(pieces, Piece{Hole: count})
		default:
			run.WriteByte(text[i])
		}
	}
	flush()
	return pieces, nil
}

// Holes lists the names a word fills in, count first and then in order of use, as the apps pass them.
func (w Word) Holes() []string {
	var holes []string
	if w.Count != "" {
		holes = append(holes, w.Count)
	}
	for _, form := range w.Forms {
		for _, piece := range form.Pieces {
			if piece.Hole != "" && !slices.Contains(holes, piece.Hole) {
				holes = append(holes, piece.Hole)
			}
		}
	}
	return holes
}

// pseudo accents, lengthens and brackets English, so debug builds show text that isn't from the word list or gets cut off.
func pseudo(english []Word) Language {
	language := Language{Tag: pseudoTag, Words: map[string]Word{}}
	for _, word := range english {
		accented := Word{Key: word.Key, Count: word.Count}
		for _, form := range word.Forms {
			var pieces []Piece
			letters := 0
			for _, piece := range form.Pieces {
				if piece.Hole == "" {
					letters += len([]rune(piece.Text))
					piece.Text = strings.Map(accent, piece.Text)
				}
				pieces = append(pieces, piece)
			}
			pieces = append([]Piece{{Text: "["}}, pieces...)
			pieces = append(pieces, Piece{Text: " " + strings.Repeat("~", (letters*2+4)/5) + "]"})
			accented.Forms = append(accented.Forms, Form{Category: form.Category, Pieces: pieces})
		}
		language.Words[word.Key] = accented
	}
	return language
}

var (
	plainLetters    = []rune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")
	accentedLetters = []rune("áƀçðéƒĝĥíĵķĺɱñóþǫŕšţúṽŵẋýžÅƁÇÐÉƑĜĤÎĴĶĻṀÑÖÞǪŔŠŢÛṼŴẊÝŽ")
)

func accent(r rune) rune {
	if i := slices.Index(plainLetters, r); i >= 0 {
		return accentedLetters[i]
	}
	return r
}
