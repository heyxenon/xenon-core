package main

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"

	"golang.org/x/image/draw"
)

// stroke is one line of the mark, as an SVG path drawn with a pen.
type stroke struct {
	D     string
	Color string
}

// mark is a mark SVG from common/logo: strokes of one width with round ends.
type mark struct {
	Width   string
	Cap     string
	Strokes []stroke
}

// readMark reads a mark's strokes. A stroke without its own colour takes
// white, which is what Android's monochrome and notification icons want.
func readMark(file string) (mark, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return mark{}, err
	}
	var svg struct {
		Width string `xml:"stroke-width,attr"`
		Cap   string `xml:"stroke-linecap,attr"`
		Paths []struct {
			D      string `xml:"d,attr"`
			Stroke string `xml:"stroke,attr"`
		} `xml:"path"`
	}
	if err := xml.Unmarshal(data, &svg); err != nil {
		return mark{}, fmt.Errorf("%s: %w", filepath.Base(file), err)
	}
	m := mark{Width: svg.Width, Cap: svg.Cap}
	for _, path := range svg.Paths {
		color := path.Stroke
		if color == "" {
			color = "#FFFFFF"
		}
		m.Strokes = append(m.Strokes, stroke{path.D, color})
	}
	return m, nil
}

// addLogo makes each app's icon from common/logo: Android's adaptive and
// notification icons, Apple's app and menu bar icons, and the desktop's window
// icon and the Linux menu's icons.
func (g generated) addLogo(root string) error {
	logo := filepath.Join(root, "common/logo")
	colored, err := readMark(filepath.Join(logo, "mark.svg"))
	if err != nil {
		return err
	}
	mono, err := readMark(filepath.Join(logo, "mark-mono.svg"))
	if err != nil {
		return err
	}
	iconFile, icon, err := readPNG(filepath.Join(logo, "icon-1024.png"))
	if err != nil {
		return err
	}
	macFile, macIcon, err := readPNG(filepath.Join(logo, "icon-mac-1024.png"))
	if err != nil {
		return err
	}

	res := "android/shared/src/main/res/"
	for path, data := range map[string]any{
		res + "drawable/ic_launcher_foreground.xml": launcher{colored, true},
		res + "drawable/ic_launcher_monochrome.xml": launcher{mono, true},
		res + "drawable/ic_notification.xml":        launcher{mono, false},
		res + "mipmap-anydpi-v26/ic_launcher.xml":   nil,
	} {
		name := "launcher.xml"
		if data == nil {
			name = "adaptive.xml"
		}
		if err := g.render(path, name, data); err != nil {
			return err
		}
	}
	// Android 7.1 (Fire TV) has no adaptive icons, so it takes a plain PNG.
	if g[res+"mipmap-xxxhdpi/ic_launcher.png"], err = encodePNG(icon, 192); err != nil {
		return err
	}
	// The launcher's background is the icon's own, so the two always match.
	r, gr, b, _ := icon.At(0, 0).RGBA()
	background := fmt.Sprintf("#%02X%02X%02X", r>>8, gr>>8, b>>8)
	if err := g.render(res+"values/ic_launcher_background.xml", "launcher_background.xml", background); err != nil {
		return err
	}

	set := "apple/Shared/Assets.xcassets/AppIcon.appiconset/"
	g[set+"icon-ios-1024.png"] = iconFile
	g[set+"icon-mac-1024.png"] = macFile
	for _, size := range []int{16, 32, 64, 128, 256, 512} {
		if g[fmt.Sprintf("%sicon-mac-%d.png", set, size)], err = encodePNG(macIcon, size); err != nil {
			return err
		}
	}
	if err := g.render(set+"Contents.json", "appiconset.json", nil); err != nil {
		return err
	}

	// The menu bar shows the mark alone, cropped to its lines by the SVG's
	// viewBox, in black that macOS recolours as a template image.
	menuBar := "apple/Shared/Assets.xcassets/MenuBarIcon.imageset/"
	if err := g.render(menuBar+"Contents.json", "imageset.json", Icon{Name: "menu-bar-icon"}); err != nil {
		return err
	}
	if err := g.render(menuBar+"menu-bar-icon.svg", "menu-bar-icon.svg", mono); err != nil {
		return err
	}

	if g["desktop/Assets/app-icon-256.png"], err = encodePNG(icon, 256); err != nil {
		return err
	}
	// Linux desktops look the app up by name in the hicolor theme, at these sizes.
	for _, size := range []int{16, 24, 32, 48, 64, 128, 256, 512} {
		if g[fmt.Sprintf("desktop/Assets/hicolor/%dx%d/apps/xenon.png", size, size)], err = encodePNG(icon, size); err != nil {
			return err
		}
	}
	g["desktop/Assets/app-icon.ico"], err = windowsIcon(icon, 256, 64, 48, 32, 24, 16)
	return err
}

// launcher is the data of an Android vector of the mark.
type launcher struct {
	Mark     mark
	Adaptive bool // an adaptive icon's 108 dp layer, of which the launcher shows the middle 72 dp
}

// readPNG returns a PNG's bytes, to copy at full size, and its image, to scale.
func readPNG(file string) ([]byte, image.Image, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, nil, err
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", filepath.Base(file), err)
	}
	return data, img, nil
}

// encodePNG scales a square image to size by size pixels and encodes it.
func encodePNG(img image.Image, size int) ([]byte, error) {
	scaled := image.NewNRGBA(image.Rect(0, 0, size, size))
	draw.CatmullRom.Scale(scaled, scaled.Bounds(), img, img.Bounds(), draw.Src, nil)
	var b bytes.Buffer
	err := png.Encode(&b, scaled)
	return b.Bytes(), err
}

// windowsIcon is an .ico file holding the image at each size, each as a PNG.
func windowsIcon(img image.Image, sizes ...int) ([]byte, error) {
	var header, images bytes.Buffer
	_ = binary.Write(&header, binary.LittleEndian, [3]uint16{0, 1, uint16(len(sizes))})
	offset := 6 + 16*len(sizes)
	for _, size := range sizes {
		data, err := encodePNG(img, size)
		if err != nil {
			return nil, err
		}
		side := byte(size) // 256 is written as 0
		_ = binary.Write(&header, binary.LittleEndian, struct {
			Width, Height, Colors, Reserved byte
			Planes, Bits                    uint16
			Size, Offset                    uint32
		}{side, side, 0, 0, 1, 32, uint32(len(data)), uint32(offset)})
		images.Write(data)
		offset += len(data)
	}
	return append(header.Bytes(), images.Bytes()...), nil
}

// addFonts copies common/fonts into each app, with the licence the font
// must travel with.
func (g generated) addFonts(root string) error {
	fonts := filepath.Join(root, "common/fonts")
	inter, err := os.ReadFile(filepath.Join(fonts, "Inter.ttf"))
	if err != nil {
		return err
	}
	licence, err := os.ReadFile(filepath.Join(fonts, "OFL.txt"))
	if err != nil {
		return err
	}
	// Android resource names are lower case.
	g["android/shared/src/main/res/font/inter.ttf"] = inter
	g["android/shared/src/main/res/raw/inter_ofl.txt"] = licence
	for _, folder := range []string{"apple/Shared/Fonts/", "desktop/Design/Fonts/"} {
		g[folder+"Inter.ttf"] = inter
		g[folder+"OFL.txt"] = licence
	}
	return nil
}
