package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// noticeFolders maps each app to the folder it packages LICENSE.txt and
// NOTICES.txt from: the apk's assets, the Apple apps' resources and the
// desktop app's install folder.
var noticeFolders = map[string]string{
	"android": "android/shared/src/main/assets/",
	"apple":   "apple/Shared/",
	"desktop": "desktop/",
}

// coreLicences are the licences of code in core that ships in the apps, added
// to NOTICES.txt in full. The Apache one also covers the other Apache-2.0 parts.
var coreLicences = []string{
	"libxenon/third_party/sherpa-onnx/LICENSE",
	"common/icons/LICENSE",
	"common/fonts/OFL.txt",
}

// noticesHeader starts NOTICES.txt. The apps link the line that starts with
// "Source: ", so keep it whole.
const noticesHeader = `xenon
Copyright (C) 2026 Gokul Adethya and Indresh P

xenon is free software: you can share and change it under the terms of the
GNU Affero General Public License, version 3, in LICENSE.txt or at
https://www.gnu.org/licenses/agpl-3.0.html.
xenon comes with ABSOLUTELY NO WARRANTY.

Source: https://github.com/heyxenon/xenon-%s/tree/%s

`

// addNotices writes each app's LICENSE.txt, xenon's licence, and NOTICES.txt:
// the copyright, the source of this release, core's and the app's
// third-party notices, and the licence texts in core and in the app's
// licences/. app is the app's repository, which holds core; run in core
// alone, it writes nothing.
func (g generated) addNotices(root, app string) error {
	own, err := os.ReadFile(filepath.Join(app, "THIRD_PARTY_NOTICES.md"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	tag, err := releaseTag(app)
	if err != nil {
		return err
	}
	licence, err := os.ReadFile(filepath.Join(root, "LICENSE"))
	if err != nil {
		return err
	}
	core, err := os.ReadFile(filepath.Join(root, "THIRD_PARTY_NOTICES.md"))
	if err != nil {
		return err
	}
	texts, err := licenceTextsOf(root, app)
	if err != nil {
		return err
	}
	for name, folder := range noticeFolders {
		notices := fmt.Appendf(nil, noticesHeader, name, tag)
		notices = append(notices, core...)
		notices = append(notices, '\n')
		notices = append(notices, own...)
		g[folder+"NOTICES.txt"] = append(notices, texts...)
		g[folder+"LICENSE.txt"] = licence
	}
	return nil
}

// licenceTextsOf is the licence texts in core, then those in the app's
// licences/, which holds its own third-party code's.
func licenceTextsOf(root, app string) ([]byte, error) {
	texts := []byte("\n# Licence texts\n")
	var err error
	for _, path := range coreLicences {
		if texts, err = appendText(texts, root, path); err != nil {
			return nil, err
		}
	}
	extra, err := filepath.Glob(filepath.Join(app, "licences", "*"))
	if err != nil {
		return nil, err
	}
	for _, path := range extra {
		if texts, err = appendText(texts, app, "licences/"+filepath.Base(path)); err != nil {
			return nil, err
		}
	}
	return texts, nil
}

// appendText adds the file at path in folder to texts, under its path.
func appendText(texts []byte, folder, path string) ([]byte, error) {
	text, err := os.ReadFile(filepath.Join(folder, path))
	if err != nil {
		return nil, err
	}
	return fmt.Appendf(texts, "\n## %s\n\n%s", path, text), nil
}

// releaseTag is the tag of the app's latest release, from release-please's
// manifest, so a build of a release links that release's source.
func releaseTag(app string) (string, error) {
	data, err := os.ReadFile(filepath.Join(app, ".release-please-manifest.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return "main", nil
	}
	if err != nil {
		return "", err
	}
	var versions map[string]string
	if err := json.Unmarshal(data, &versions); err != nil {
		return "", fmt.Errorf(".release-please-manifest.json: %w", err)
	}
	if versions["."] == "" {
		return "main", nil
	}
	return "v" + versions["."], nil
}
