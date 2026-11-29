package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// Look is common/look/tokens.json: xenon's colours, sizes, font and motion.
type Look struct {
	Colors   map[string]Color      `json:"colors"`
	Space    map[string]int        `json:"space"`    // points (dp on Android)
	Radius   map[string]int        `json:"radius"`   // points
	Target   map[string]int        `json:"target"`   // the smallest a control may be on each kind of device
	Size     map[string]int        `json:"size"`     // fixed sizes of particular things, such as the quick-ask panel's width
	TextSize map[string]int        `json:"textSize"` // points (sp on Android)
	Font     string                `json:"font"`
	Motion   map[string]int        `json:"motion"` // milliseconds
	Curves   map[string][4]float64 `json:"curves"` // cubic Bézier control points: x1, y1, x2, y2
}

// Color is one colour role, with its shade in light mode and in dark mode.
type Color struct {
	Light Hex `json:"light"`
	Dark  Hex `json:"dark"`
}

// Hex is a colour as CSS writes it, RRGGBB or RRGGBBAA, without the #.
type Hex string

var hexColor = regexp.MustCompile(`^#([0-9A-Fa-f]{6}|[0-9A-Fa-f]{8})$`)

func (h *Hex) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	if !hexColor.MatchString(s) {
		return fmt.Errorf("%q isn't a colour: write #RRGGBB, or #RRGGBBAA with the opacity last", s)
	}
	*h = Hex(strings.ToUpper(s[1:]))
	return nil
}

// ARGB is the colour as AARRGGBB, the order the apps take.
func (h Hex) ARGB() string {
	if len(h) == 6 {
		return "FF" + string(h)
	}
	return string(h[6:]) + string(h[:6])
}

func readLook(root string) (Look, error) {
	var look Look
	if err := readJSON(root, "common/look/tokens.json", &look); err != nil {
		return look, err
	}
	for name, color := range look.Colors {
		if color.Light == "" || color.Dark == "" {
			return look, fmt.Errorf("common/look/tokens.json: %s needs a light and a dark shade", name)
		}
	}
	return look, nil
}

// addLook makes each app's file of colours, spacing, text sizes and motion.
func (g generated) addLook(root string) error {
	look, err := readLook(root)
	if err != nil {
		return err
	}
	for path, template := range map[string]string{
		"android/shared/src/main/kotlin/dev/xenon/design/Look.kt": "Look.kt",
		"apple/Shared/Design/Look.swift":                          "Look.swift",
		"desktop/Design/Look.axaml":                               "Look.axaml",
	} {
		if err := g.render(path, template, look); err != nil {
			return err
		}
	}
	// Android picks values-night/ in dark mode.
	if err := g.render("android/shared/src/main/res/values/colors.xml", "colors.xml", shades{look.Colors, false}); err != nil {
		return err
	}
	return g.render("android/shared/src/main/res/values-night/colors.xml", "colors.xml", shades{look.Colors, true})
}

// shades is the data of an Android colours file, one shade of each colour.
type shades struct {
	Colors map[string]Color
	Dark   bool
}
