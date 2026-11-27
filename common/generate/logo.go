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
	"regexp"

	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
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
// notification icons, Apple's app icon, and the desktop's window icon.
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
		res + "mipmap-anydpi/ic_launcher.xml":       nil,
	} {
		name := "launcher.xml"
		if data == nil {
			name = "adaptive.xml"
		}
		if err := g.render(path, name, data); err != nil {
			return err
		}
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

	menuBar := "apple/Shared/Assets.xcassets/MenuBarIcon.imageset/"
	if err := g.render(menuBar+"Contents.json", "menubar.json", nil); err != nil {
		return err
	}
	monoSVG, err := os.ReadFile(filepath.Join(logo, "mark-mono.svg"))
	if err != nil {
		return err
	}
	// The menu bar shows the mark alone, cropped to its lines, in black that
	// macOS recolours as a template image.
	if g[menuBar+"menu-bar-icon.png"], err = renderMark(monoSVG, "#000000", 20, 10, true); err != nil {
		return err
	}
	if g[menuBar+"menu-bar-icon@2x.png"], err = renderMark(monoSVG, "#000000", 40, 20, true); err != nil {
		return err
	}
	// The tray shows it in a grey that reads on light and dark panels alike.
	if g["desktop/Assets/tray-icon.png"], err = renderMark(monoSVG, trayGrey, 64, 64, false); err != nil {
		return err
	}

	if g["desktop/Assets/app-icon-256.png"], err = encodePNG(icon, 256); err != nil {
		return err
	}
	g["desktop/Assets/app-icon.ico"], err = windowsIcon(icon, 256, 64, 48, 32, 24, 16)
	return err
}

// trayGrey is the desktop tray icon's colour.
const trayGrey = "#7F7F7F"

var (
	svgTag = regexp.MustCompile(`<svg[^>]*>`)
	paint  = regexp.MustCompile(` (fill|stroke|stroke-width|stroke-linecap)="[^"]*"`)
)

// renderMark draws an SVG mark in one colour at width by height pixels:
// either its whole view box, or cropped to its lines.
func renderMark(svg []byte, color string, width, height int, cropped bool) ([]byte, error) {
	svg = bytes.ReplaceAll(svg, []byte("currentColor"), []byte(color))
	// oksvg doesn't pass the root's paint on to its paths, so a group does.
	root := svgTag.Find(svg)
	group := append([]byte("<g"), bytes.Join(paint.FindAll(root, -1), nil)...)
	svg = bytes.Replace(svg, root, append(append(root, group...), '>'), 1)
	svg = bytes.Replace(svg, []byte("</svg>"), []byte("</g></svg>"), 1)
	icon, err := oksvg.ReadIconStream(bytes.NewReader(svg))
	if err != nil {
		return nil, err
	}
	// oksvg keeps line widths in pixels, so draw at the view box's own size
	// and scale the picture instead.
	w, h := int(icon.ViewBox.W), int(icon.ViewBox.H)
	icon.SetTarget(0, 0, float64(w), float64(h))
	drawn := image.NewNRGBA(image.Rect(0, 0, w, h))
	icon.Draw(rasterx.NewDasher(w, h, rasterx.NewScannerGV(w, h, drawn, drawn.Bounds())), 1)
	area := drawn.Bounds()
	if cropped {
		area = widen(ink(drawn), width, height)
	}
	out := image.NewNRGBA(image.Rect(0, 0, width, height))
	draw.CatmullRom.Scale(out, out.Bounds(), drawn, area, draw.Src, nil)
	var b bytes.Buffer
	err = png.Encode(&b, out)
	return b.Bytes(), err
}

// ink is the smallest rectangle holding everything drawn.
func ink(img *image.NRGBA) image.Rectangle {
	var lines image.Rectangle
	for y := img.Rect.Min.Y; y < img.Rect.Max.Y; y++ {
		for x := img.Rect.Min.X; x < img.Rect.Max.X; x++ {
			if img.NRGBAAt(x, y).A > 0 {
				lines = lines.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return lines
}

// widen grows an area about its centre to width:height, so scaling keeps its shape.
func widen(area image.Rectangle, width, height int) image.Rectangle {
	w, h := area.Dx(), area.Dy()
	if w*height > h*width {
		h = (w*height + width - 1) / width
	} else {
		w = (h*width + height - 1) / height
	}
	centre := area.Min.Add(area.Size().Div(2))
	return image.Rect(centre.X-w/2, centre.Y-h/2, centre.X-w/2+w, centre.Y-h/2+h)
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
	binary.Write(&header, binary.LittleEndian, [3]uint16{0, 1, uint16(len(sizes))})
	offset := 6 + 16*len(sizes)
	for _, size := range sizes {
		data, err := encodePNG(img, size)
		if err != nil {
			return nil, err
		}
		side := byte(size) // 256 is written as 0
		binary.Write(&header, binary.LittleEndian, struct {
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
