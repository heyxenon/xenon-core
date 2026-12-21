package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNoticesLinkTheReleasesSource(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	app := t.TempDir()
	if err := os.Mkdir(filepath.Join(app, "licences"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"THIRD_PARTY_NOTICES.md":        "# The app's notices\n",
		".release-please-manifest.json": `{ ".": "1.2.3" }`,
		"licences/LGPL-3.0.txt":         "GNU LESSER GENERAL PUBLIC LICENSE\n",
	} {
		if err := os.WriteFile(filepath.Join(app, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files := generated{}
	if err := files.addNotices(root, app); err != nil {
		t.Fatal(err)
	}
	notices := string(files["desktop/NOTICES.txt"])
	for _, want := range []string{
		"\nSource: https://github.com/heyxenon/xenon-desktop/tree/v1.2.3\n",
		"## Downloaded at run time",
		"# The app's notices",
		"Apache License",
		"## licences/LGPL-3.0.txt\n\nGNU LESSER",
	} {
		if !strings.Contains(notices, want) {
			t.Errorf("NOTICES.txt lacks %q", want)
		}
	}
}
