package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// addWords makes each app's words in every language, and the pseudo-language for debug builds.
func (g generated) addWords(root string) error {
	words, err := readWords(root)
	if err != nil {
		return err
	}
	for _, language := range words.Translations {
		if missing := len(words.English) - len(language.Words); missing > 0 {
			fmt.Printf("design: %s lacks %d of %d words, which show in English\n", language.Tag, missing, len(words.English))
		}
	}
	groups, err := accessors(words.English)
	if err != nil {
		return err
	}
	if err := g.addAndroidWords(words, groups); err != nil {
		return err
	}
	if err := g.addAppleWords(words, groups); err != nil {
		return err
	}
	return g.addDesktopWords(words, groups)
}

// languages lists English first, then the translations.
func (w Words) languages() []Language {
	return append([]Language{asLanguage("en", w.English)}, w.Translations...)
}

func (g generated) addAndroidWords(words Words, groups []group) error {
	res := "android/shared/src/main/res/"
	var tags []string
	for _, language := range words.languages() {
		folder := "values"
		if language.Tag != "en" {
			folder = androidFolder(language.Tag)
		}
		if err := g.render(res+folder+"/words.xml", "words.xml", androidStrings(words.English, language)); err != nil {
			return err
		}
		tags = append(tags, language.Tag)
	}
	if err := g.render(res+"xml/locales_config.xml", "locales_config.xml", tags); err != nil {
		return err
	}
	debug := "android/shared/src/debug/res/" + androidFolder(pseudoTag) + "/words.xml"
	if err := g.render(debug, "words.xml", androidStrings(words.English, pseudo(words.English))); err != nil {
		return err
	}
	return g.render("android/shared/src/main/kotlin/dev/xenon/design/Words.kt", "Words.kt", groups)
}

func (g generated) addAppleWords(words Words, groups []group) error {
	catalog, err := appleCatalog(words.English, words.languages())
	if err != nil {
		return err
	}
	g["apple/Shared/Words.xcstrings"] = catalog
	return g.render("apple/Shared/Design/Words.swift", "Words.swift", groups)
}

func (g generated) addDesktopWords(words Words, groups []group) error {
	var languages []desktopLanguage
	for _, language := range words.languages() {
		languages = append(languages, desktopWords(words.English, language, false))
	}
	languages = append(languages, desktopWords(words.English, pseudo(words.English), true))
	return g.render("desktop/Design/Words.g.cs", "Words.g.cs", struct {
		Groups    []group
		Languages []desktopLanguage
	}{groups, languages})
}

// androidString is a string, or a plural with one item per category, in an Android strings file.
type androidString struct {
	Name  string
	Text  string
	Items []androidItem
}

type androidItem struct{ Quantity, Text string }

// androidStrings leaves out the words a language lacks, so Android shows English's.
func androidStrings(english []Word, language Language) []androidString {
	var out []androidString
	for _, source := range english {
		word, ok := language.Words[source.Key]
		if !ok {
			continue
		}
		s := androidString{Name: accessor{Key: source.Key}.Resource()}
		holes := source.Holes()
		if word.Count == "" {
			s.Text = androidText(word.Forms[0].Pieces, holes, "")
		} else {
			for _, form := range word.Forms {
				s.Items = append(s.Items, androidItem{form.Category, androidText(form.Pieces, holes, word.Count)})
			}
		}
		out = append(out, s)
	}
	return out
}

var androidEscape = strings.NewReplacer(`\`, `\\`, `'`, `\'`, `"`, `\"`, "\n", `\n`, "&", "&amp;", "<", "&lt;", ">", "&gt;")

// androidText writes a form with positional arguments, %1$s for text and %1$d for the count.
func androidText(pieces []Piece, holes []string, count string) string {
	var b strings.Builder
	for _, piece := range pieces {
		place := slices.Index(holes, piece.Hole) + 1
		switch {
		case piece.Hole != "" && piece.Hole == count:
			fmt.Fprintf(&b, "%%%d$d", place)
		case piece.Hole != "":
			fmt.Fprintf(&b, "%%%d$s", place)
		case len(holes) > 0:
			b.WriteString(androidEscape.Replace(strings.ReplaceAll(piece.Text, "%", "%%")))
		default:
			b.WriteString(androidEscape.Replace(piece.Text))
		}
	}
	text := b.String()
	if strings.HasPrefix(text, "@") || strings.HasPrefix(text, "?") {
		text = `\` + text
	}
	return text
}

// androidFolder returns a language's values folder, such as values-de, values-pt-rBR or values-b+zh+Hant.
func androidFolder(tag string) string {
	parts := strings.Split(tag, "-")
	switch {
	case len(parts) == 1:
		return "values-" + tag
	case len(parts) == 2 && len(parts[1]) == 2:
		return "values-" + parts[0] + "-r" + strings.ToUpper(parts[1])
	}
	return "values-b+" + strings.Join(parts, "+")
}

// The String Catalog's format.
type (
	catalog struct {
		SourceLanguage string                  `json:"sourceLanguage"`
		Strings        map[string]catalogEntry `json:"strings"`
		Version        string                  `json:"version"`
	}
	catalogEntry struct {
		ExtractionState string                  `json:"extractionState"`
		Localizations   map[string]localization `json:"localizations"`
	}
	localization struct {
		StringUnit    stringUnit              `json:"stringUnit"`
		Substitutions map[string]substitution `json:"substitutions,omitempty"`
	}
	stringUnit struct {
		State string `json:"state"`
		Value string `json:"value"`
	}
	substitution struct {
		ArgNum          int    `json:"argNum"`
		FormatSpecifier string `json:"formatSpecifier"`
		Variations      struct {
			Plural map[string]variation `json:"plural"`
		} `json:"variations"`
	}
	variation struct {
		StringUnit stringUnit `json:"stringUnit"`
	}
)

// appleCatalog writes every language's words as Xcode does, so opening the catalog in Xcode changes nothing.
func appleCatalog(english []Word, languages []Language) ([]byte, error) {
	words := catalog{SourceLanguage: "en", Strings: map[string]catalogEntry{}, Version: "1.0"}
	for _, source := range english {
		entry := catalogEntry{ExtractionState: "manual", Localizations: map[string]localization{}}
		for _, language := range languages {
			if word, ok := language.Words[source.Key]; ok {
				entry.Localizations[language.Tag] = appleLocalization(word, source.Holes())
			}
		}
		words.Strings[source.Key] = entry
	}
	var b bytes.Buffer
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(words); err != nil {
		return nil, err
	}
	return catalogKey.ReplaceAll(b.Bytes(), []byte(`$1" : `)), nil
}

// catalogKey matches a key at the start of a line of indented JSON.
var catalogKey = regexp.MustCompile(`(?m)^(\s*"(?:[^"\\]|\\.)*)": `)

// appleLocalization writes a plural as a substitution of the count, since it may hold other holes too.
func appleLocalization(word Word, holes []string) localization {
	if word.Count == "" {
		return localization{StringUnit: stringUnit{"translated", appleText(word.Forms[0].Pieces, holes, "")}}
	}
	count := substitution{ArgNum: 1, FormatSpecifier: "lld"}
	count.Variations.Plural = map[string]variation{}
	for _, form := range word.Forms {
		count.Variations.Plural[form.Category] = variation{stringUnit{"translated", appleText(form.Pieces, holes, word.Count)}}
	}
	return localization{
		StringUnit:    stringUnit{"translated", "%#@" + word.Count + "@"},
		Substitutions: map[string]substitution{word.Count: count},
	}
}

// appleText writes a form with positional arguments, %1$@ for text and %arg for the count.
func appleText(pieces []Piece, holes []string, count string) string {
	var b strings.Builder
	for _, piece := range pieces {
		switch {
		case piece.Hole != "" && piece.Hole == count:
			b.WriteString("%arg")
		case piece.Hole != "":
			fmt.Fprintf(&b, "%%%d$@", slices.Index(holes, piece.Hole)+1)
		case len(holes) > 0:
			b.WriteString(strings.ReplaceAll(piece.Text, "%", "%%"))
		default:
			b.WriteString(piece.Text)
		}
	}
	return b.String()
}

// group is one group of words, such as Words.Chat, in Words.swift and Words.g.cs.
type group struct {
	Name  string
	Words []accessor
}

// accessor is how app code asks for one word, such as Words.Chat.send.
type accessor struct {
	Key   string
	Name  string // send, sendFailed
	Holes []hole
}

// Resource is the word's Android resource name, such as chat_send.
func (a accessor) Resource() string { return strings.ReplaceAll(a.Key, ".", "_") }

// Plural reports whether the word varies by a count, so Android keeps it in R.plurals.
func (a accessor) Plural() bool {
	return len(a.Holes) > 0 && a.Holes[0].Count
}

// hole is one argument of a word's accessor.
type hole struct {
	Name  string
	Count bool // the number a plural varies by; the others are text
}

// accessors groups English's words by the first part of their keys.
func accessors(english []Word) ([]group, error) {
	var groups []group
	for _, word := range english {
		groupName, key, _ := strings.Cut(word.Key, ".")
		if pascal(key) == pascal(groupName) {
			return nil, fmt.Errorf("%s: C# can't name a word as its group; choose another key", word.Key)
		}
		if len(groups) == 0 || groups[len(groups)-1].Name != pascal(groupName) {
			groups = append(groups, group{Name: pascal(groupName)})
		}
		a := accessor{Key: word.Key, Name: camel(key)}
		for _, name := range word.Holes() {
			a.Holes = append(a.Holes, hole{Name: name, Count: name == word.Count})
		}
		last := &groups[len(groups)-1]
		last.Words = append(last.Words, a)
	}
	return groups, nil
}

// camel turns a key such as send_failed into sendFailed.
func camel(key string) string {
	name := pascal(key)
	return strings.ToLower(name[:1]) + name[1:]
}

// desktopLanguage is one language's words in Words.g.cs.
type desktopLanguage struct {
	Tag   string
	Debug bool // only in debug builds, as the pseudo-language is
	Words []desktopWord
}

type desktopWord struct{ Key, Text string }

// desktopWords leaves out the words a language lacks, so the app shows English's.
func desktopWords(english []Word, language Language, debug bool) desktopLanguage {
	out := desktopLanguage{Tag: language.Tag, Debug: debug}
	for _, source := range english {
		if word, ok := language.Words[source.Key]; ok {
			out.Words = append(out.Words, desktopWord{word.Key, csharpString(messageFormat(word))})
		}
	}
	return out
}

// messageFormat writes a word for MessageFormat.NET, which formats only the words with holes.
func messageFormat(word Word) string {
	if len(word.Holes()) == 0 {
		var b strings.Builder
		for _, piece := range word.Forms[0].Pieces {
			b.WriteString(piece.Text)
		}
		return b.String()
	}
	if word.Count == "" {
		return icuText(word.Forms[0], "")
	}
	var forms []string
	for _, form := range word.Forms {
		forms = append(forms, form.Category+" {"+icuText(form, word.Count)+"}")
	}
	return "{" + word.Count + ", plural, " + strings.Join(forms, " ") + "}"
}

// icuText writes a form as ICU MessageFormat, doubling each ' so none starts a quote.
func icuText(form Form, count string) string {
	var b strings.Builder
	for _, piece := range form.Pieces {
		switch {
		case piece.Hole == "":
			b.WriteString(strings.ReplaceAll(piece.Text, "'", "''"))
		case piece.Hole == count:
			b.WriteString("#")
		default:
			b.WriteString("{" + piece.Hole + "}")
		}
	}
	return b.String()
}

var csharpEscape = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\t", `\t`)

func csharpString(text string) string { return `"` + csharpEscape.Replace(text) + `"` }
