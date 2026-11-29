package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestColorsPutOpacityFirst(t *testing.T) {
	for source, want := range map[string]string{
		`"#fafcff"`:   "FFFAFCFF",
		`"#2060E040"`: "402060E0",
	} {
		var color Hex
		if err := json.Unmarshal([]byte(source), &color); err != nil {
			t.Fatal(err)
		}
		if color.ARGB() != want {
			t.Errorf("%s became %s, want %s", source, color.ARGB(), want)
		}
	}
	var color Hex
	if json.Unmarshal([]byte(`"#FFF"`), &color) == nil {
		t.Error("a three-digit colour was taken")
	}
}

func TestIconsKeepOnlyTheirOutline(t *testing.T) {
	file := filepath.Join(t.TempDir(), "icon.svg")
	read := func(svg string) (string, error) {
		if err := os.WriteFile(file, []byte(svg), 0o644); err != nil {
			t.Fatal(err)
		}
		return pathOf(file)
	}

	path, err := read(`<svg viewBox="0 0 20 20" fill="none"><path d="M1 1Z" fill="#212121"/><path d="M2 2Z"/></svg>`)
	if err != nil || path != "M1 1Z M2 2Z" {
		t.Errorf("got %q, %v; want both paths joined", path, err)
	}
	for _, svg := range []string{
		`<svg viewBox="0 0 24 24"><path d="M1 1Z"/></svg>`,
		`<svg viewBox="0 0 20 20"><circle r="2"/><path d="M1 1Z"/></svg>`,
		`<svg viewBox="0 0 20 20"><path d="M1 1Z" fill-rule="evenodd"/></svg>`,
		`<svg viewBox="0 0 20 20"></svg>`,
	} {
		if _, err := read(svg); err == nil {
			t.Errorf("took %s", svg)
		}
	}
}
