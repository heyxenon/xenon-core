package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func mustParse(t *testing.T, key, text string) Word {
	t.Helper()
	word, err := parse(key, text)
	if err != nil {
		t.Fatal(err)
	}
	return word
}

func TestEachAppGetsTheSameWord(t *testing.T) {
	plural := mustParse(t, "tools.add_event_ask", "{minutes, plural, one {Add “{title}” at {time}, for # minute?} other {Add “{title}” at {time}, for # minutes?}}")
	holes := plural.Holes()
	if !slices.Equal(holes, []string{"minutes", "title", "time"}) {
		t.Fatalf("holes are %v; want the count first, then the others in order", holes)
	}
	for _, c := range []struct{ app, got, want string }{
		{"android", androidText(plural.Forms[0].Pieces, holes, "minutes"), "Add “%2$s” at %3$s, for %1$d minute?"},
		{"apple", appleText(plural.Forms[1].Pieces, holes, "minutes"), "Add “%2$@” at %3$@, for %arg minutes?"},
		{"desktop", messageFormat(plural), "{minutes, plural, one {Add “{title}” at {time}, for # minute?} other {Add “{title}” at {time}, for # minutes?}}"},
	} {
		if c.got != c.want {
			t.Errorf("%s: got %q, want %q", c.app, c.got, c.want)
		}
	}

	failed := mustParse(t, "chat.failed", "xenon couldn't finish that: 100% {why}")
	if got, want := androidText(failed.Forms[0].Pieces, failed.Holes(), ""), `xenon couldn\'t finish that: 100%% %1$s`; got != want {
		t.Errorf("android: got %q, want %q", got, want)
	}
	if got, want := messageFormat(failed), "xenon couldn''t finish that: 100% {why}"; got != want {
		t.Errorf("desktop: got %q, want %q", got, want)
	}
}

func TestWordsMustBeWritable(t *testing.T) {
	for _, text := range []string{
		"Hello {}",
		"Hello {name",
		"Hello }",
		"{count, plural, one {# chat}}",
		"{count, plural, single {# chat} other {# chats}}",
		"{count, plural, one {# chat} other {# chats}} more",
	} {
		if _, err := parse("chat.x", text); err == nil {
			t.Errorf("took %q", text)
		}
	}
}

func TestTranslationsFillInEnglishsHoles(t *testing.T) {
	english := map[string]Word{
		"chat.failed": mustParse(t, "chat.failed", "xenon couldn't finish that: {why}"),
		"chat.tools":  mustParse(t, "chat.tools", "{count, plural, one {Used # tool} other {Used # tools}}"),
	}
	if err := matches(mustParse(t, "chat.tools", "{count, plural, one {# narzędzie} few {# narzędzia} many {# narzędzi} other {# narzędzia}}"), english); err != nil {
		t.Error(err)
	}
	for key, text := range map[string]string{
		"chat.failed": "xenon konnte das nicht beenden: {reason}",
		"chat.tools":  "Werkzeuge benutzt",
		"chat.gone":   "Weg",
	} {
		if err := matches(mustParse(t, key, text), english); err == nil {
			t.Errorf("took %s: %q", key, text)
		}
	}
}

func TestLookupsFindEachWordByItsKey(t *testing.T) {
	groups, err := accessors([]Word{
		mustParse(t, "chat.send", "Send"),
		mustParse(t, "tools.add_event_ask", "{minutes, plural, one {Add “{title}” at {time}, for # minute?} other {Add “{title}” at {time}, for # minutes?}}"),
	})
	if err != nil {
		t.Fatal(err)
	}
	send, ask := groups[0].Words[0], groups[1].Words[0]
	if send.Resource() != "chat_send" || send.Plural() || len(send.Holes) != 0 {
		t.Errorf("chat.send maps to %s, plural %v, holes %v", send.Resource(), send.Plural(), send.Holes)
	}
	want := []hole{{"minutes", true}, {"title", false}, {"time", false}}
	if ask.Resource() != "tools_add_event_ask" || !ask.Plural() || !slices.Equal(ask.Holes, want) {
		t.Errorf("tools.add_event_ask maps to %s, plural %v, holes %v", ask.Resource(), ask.Plural(), ask.Holes)
	}
}

// The Siri phrase is each language's Tell xenon, with the app's name in it.
func TestShortcutPhraseNamesTheApp(t *testing.T) {
	spanish := Language{Tag: "es", Words: map[string]Word{"plugins.tell_xenon": mustParse(t, "plugins.tell_xenon", "Decirle a xenon")}}
	phrases := appleShortcuts([]Language{spanish})
	if got := phrases.Strings[shortcutPhrase].Localizations["es"].StringUnit.Value; got != "Decirle a ${applicationName}" {
		t.Errorf("the Spanish phrase is %q", got)
	}
}

func TestEnglishForLibxenonIsCurrent(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	words, err := readWords(root)
	if err != nil {
		t.Fatal(err)
	}
	want, err := englishGo(words.English)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, englishFile))
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("%s is out of date; run go run . in common/generate", englishFile)
	}
}
