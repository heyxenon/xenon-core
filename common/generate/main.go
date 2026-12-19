// Command generate writes every app's look, icons, words, logo, font and licence notices from the sources in common/.
//
// Each app's build runs it, so what it writes isn't checked in: Gradle's
// generate task, the desktop project's Generate target, and Xcode's pre-build
// script. Before the first xcodegen, run it by hand from common/generate:
//
//	go run .
//
// It overwrites the files it writes, so edit the sources instead. An icon is
// a Fluent UI System Icons 20 px Regular SVG, listed with its Fluent name in
// common/icons/icons.json. A word is ICU MessageFormat in
// common/words/en.json: whole sentences with {holes}, and a plural that covers
// the whole text.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "generate:", err)
		os.Exit(1)
	}
}

func run() error {
	root, err := repoRoot()
	if err != nil {
		return err
	}
	files := generated{}
	if err := files.addLook(root); err != nil {
		return err
	}
	if err := files.addIcons(root); err != nil {
		return err
	}
	if err := files.addWords(root); err != nil {
		return err
	}
	if err := files.addLogo(root); err != nil {
		return err
	}
	if err := files.addFonts(root); err != nil {
		return err
	}
	if err := files.addNotices(root, filepath.Dir(root)); err != nil {
		return err
	}
	return files.write(filepath.Dir(root))
}

// repoRoot returns core's top folder, which every path read here is relative
// to, without needing git, since builds may run from a copy without it.
func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "common/look/tokens.json")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("run it inside xenon-core")
		}
		dir = parent
	}
}

// readJSON reads path into v, refusing unknown fields so a misspelt one fails.
func readJSON(root, path string, v any) error {
	f, err := os.Open(filepath.Join(root, path))
	if err != nil {
		return err
	}
	defer f.Close()
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}
