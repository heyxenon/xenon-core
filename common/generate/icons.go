package main

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Icon is one of xenon's 20-by-20 icons from common/icons.
type Icon struct {
	Name     string // its file's name, such as "chevron-right"
	Mirrored bool   // flipped in right-to-left languages, as arrows are
	Path     string // its outline as SVG path data
}

// Snake is the icon's name as Android resources take it, such as chevron_right.
func (i Icon) Snake() string { return strings.ReplaceAll(i.Name, "-", "_") }

// readIcons reads every icon that common/icons/icons.json lists.
func readIcons(root string) ([]Icon, error) {
	folder := filepath.Join(root, "common/icons")
	data, err := os.ReadFile(filepath.Join(folder, "icons.json"))
	if err != nil {
		return nil, err
	}
	var list Ordered[struct {
		Fluent   string `json:"fluent"` // the icon's name in Fluent's set, for people who update it
		Mirrored bool   `json:"mirrored"`
	}]
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("common/icons/icons.json: %w", err)
	}
	var icons []Icon
	listed := map[string]bool{}
	for _, entry := range list {
		path, err := pathOf(filepath.Join(folder, entry.Name+".svg"))
		if err != nil {
			return nil, fmt.Errorf("common/icons/%s.svg: %w", entry.Name, err)
		}
		icons = append(icons, Icon{Name: entry.Name, Mirrored: entry.Value.Mirrored, Path: path})
		listed[entry.Name+".svg"] = true
	}
	files, err := filepath.Glob(filepath.Join(folder, "*.svg"))
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		if !listed[filepath.Base(file)] {
			return nil, fmt.Errorf("common/icons/%s isn't in icons.json", filepath.Base(file))
		}
	}
	return icons, nil
}

// pathOf returns an icon's outline, refusing an SVG that draws anything else.
func pathOf(file string) (string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	var svg struct {
		ViewBox string `xml:"viewBox,attr"`
		Paths   []struct {
			D        string `xml:"d,attr"`
			FillRule string `xml:"fill-rule,attr"`
		} `xml:"path"`
		Others []struct {
			XMLName xml.Name
		} `xml:",any"`
	}
	if err := xml.Unmarshal(data, &svg); err != nil {
		return "", err
	}
	switch {
	case svg.ViewBox != "0 0 20 20":
		return "", errors.New(`its viewBox must be "0 0 20 20", as Fluent's 20 px icons are`)
	case len(svg.Others) > 0:
		return "", fmt.Errorf("it may hold only <path> elements, not <%s>", svg.Others[0].XMLName.Local)
	case len(svg.Paths) == 0:
		return "", errors.New("it has no <path>")
	}
	var outline []string
	for _, path := range svg.Paths {
		if path.FillRule != "" && path.FillRule != "nonzero" {
			return "", errors.New(`its paths must fill as "nonzero", the default`)
		}
		outline = append(outline, path.D)
	}
	return strings.Join(outline, " "), nil
}

// addIcons makes each app's icons from common/icons.
func (g generated) addIcons(root string) error {
	icons, err := readIcons(root)
	if err != nil {
		return err
	}
	for _, icon := range icons {
		if err := g.render("android/shared/src/main/res/drawable/icon_"+icon.Snake()+".xml", "icon.xml", icon); err != nil {
			return err
		}
		set := "apple/Shared/Assets.xcassets/Icons/" + icon.Name + ".imageset/"
		if err := g.render(set+"Contents.json", "imageset.json", icon); err != nil {
			return err
		}
		if err := g.render(set+icon.Name+".svg", "icon.svg", icon); err != nil {
			return err
		}
	}
	if err := g.render("apple/Shared/Assets.xcassets/Icons/Contents.json", "folder.json", nil); err != nil {
		return err
	}
	return g.render("desktop/Design/Icons.axaml", "Icons.axaml", icons)
}
