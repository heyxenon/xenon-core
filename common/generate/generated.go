package main

import (
	"bytes"
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"unicode"
)

// generated holds every file the command writes, keyed by its path in the repo.
type generated map[string][]byte

// owned lists the files only this command writes, so it can delete leftovers.
var owned = []string{
	"android/shared/src/main/res/drawable/icon_*.xml",
	"apple/Shared/Assets.xcassets/Icons/*.imageset/*",
	"android/shared/src/main/res/values*/words.xml",
}

//go:embed templates
var templateFiles embed.FS

var templates = template.Must(template.New("").Funcs(template.FuncMap{
	"pascal":    pascal,
	"number":    number,
	"seconds":   seconds,
	"swiftName": swiftName,
	"quote":     strconv.Quote,
}).ParseFS(templateFiles, "templates/*"))

// render fills in a template and keeps the result as the file at path.
func (g generated) render(path, name string, data any) error {
	var b bytes.Buffer
	if err := templates.ExecuteTemplate(&b, name, data); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	g[path] = b.Bytes()
	return nil
}

// apps maps each app folder to a file only that app has, so the command writes
// into the app repo that holds this one and never into a folder that merely
// shares the name.
var apps = map[string]string{
	"android": "settings.gradle.kts",
	"apple":   "project.yml",
	"desktop": "Xenon.Desktop.csproj",
}

// write writes every file that changed for the apps beside core, so builds see
// unchanged ones as up to date, and deletes owned files that are no longer made.
func (g generated) write(root string) error {
	for path := range g {
		app, _, _ := strings.Cut(path, "/")
		if _, err := os.Stat(filepath.Join(root, app, apps[app])); err != nil {
			delete(g, path)
		}
	}
	leftovers, err := g.leftovers(root)
	if err != nil {
		return err
	}
	for _, path := range leftovers {
		full := filepath.Join(root, path)
		if err := os.Remove(full); err != nil {
			return err
		}
		os.Remove(filepath.Dir(full)) // an icon's folder goes once it's empty
	}
	for path, content := range g {
		full := filepath.Join(root, path)
		if old, err := os.ReadFile(full); err == nil && bytes.Equal(old, content) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, content, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// leftovers lists the owned files on disk that the command no longer makes.
func (g generated) leftovers(root string) ([]string, error) {
	var paths []string
	for _, pattern := range owned {
		matches, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil {
			return nil, err
		}
		for _, match := range matches {
			path, err := filepath.Rel(root, match)
			if err != nil {
				return nil, err
			}
			path = filepath.ToSlash(path)
			if _, made := g[path]; !made {
				paths = append(paths, path)
			}
		}
	}
	return paths, nil
}

// pascal turns a name such as markBlue or chevron-right into MarkBlue or ChevronRight.
func pascal(name string) string {
	var b strings.Builder
	upper := true
	for _, r := range name {
		if r == '-' || r == '_' {
			upper = true
			continue
		}
		if upper {
			r = unicode.ToUpper(r)
			upper = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

// number writes n as briefly as it can, such as 0.2 or 16.
func number(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) }

// seconds turns milliseconds into seconds, such as 150 into 0.15.
func seconds(milliseconds int) string { return number(float64(milliseconds) / 1000) }

// swiftName puts a name in backticks when it's a Swift keyword, such as continue.
func swiftName(name string) string {
	if slices.Contains(swiftKeywords, name) {
		return "`" + name + "`"
	}
	return name
}

var swiftKeywords = strings.Fields(`as associatedtype break case catch class continue default defer deinit do
	else enum extension fallthrough false fileprivate for func guard if import in init inout internal is let
	nil operator private protocol public repeat rethrows return self static struct subscript super switch
	throw throws true try typealias var where while`)
