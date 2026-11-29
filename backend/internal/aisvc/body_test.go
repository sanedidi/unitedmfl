package aisvc

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"
)

func TestBodyAlpha(t *testing.T) {
	const w, h = 600, 800
	green := color.RGBA{0x08, 0xF0, 0x10, 0xFF}
	master, jersey := fakeMaster(w, h, green, true)
	plate, head, _, exact, err := buildPlate(master, keyByName("green"))
	if err != nil || !exact {
		t.Fatalf("buildPlate: exact=%v err=%v", exact, err)
	}
	alpha, tmpl, ok := bodyAlpha(plate, head)
	if !ok {
		t.Fatal("bodyAlpha refused a flat backdrop")
	}
	inner := image.Rect(jersey.Min.X+3, jersey.Min.Y+h*3/100+6, jersey.Max.X-3, jersey.Max.Y) // below the neck (dilated 3 px + 2 px rim)
	for y := inner.Min.Y; y < inner.Max.Y; y++ {
		for x := inner.Min.X; x < inner.Max.X; x++ {
			if a := alpha.GrayAt(x, y).Y; a != 0 {
				t.Fatalf("jersey pixel %d,%d is editable (alpha %d)", x, y, a)
			}
		}
	}
	for _, p := range []image.Point{{2, 2}, {w - 3, h / 3}, {w / 20, h * 3 / 4}, {w - w/20, h - 3}, {w / 2, h * 28 / 100}} {
		if a := alpha.GrayAt(p.X, p.Y).Y; a != 255 {
			t.Fatalf("point %v should be editable (backdrop, arm area or head), alpha %d", p, a)
		}
	}
	if c := tmpl.RGBAAt(w/2, h*28/100); c != studioGrey {
		t.Fatalf("template still shows the silhouette: %v", c)
	}

	// the model paints red everywhere: the jersey must come out pixel-identical
	gen := image.NewRGBA(image.Rect(0, 0, 1024, 1536)) // another size: stretched back
	draw.Draw(gen, gen.Bounds(), &image.Uniform{color.RGBA{0xE0, 0x20, 0x20, 0xFF}}, image.Point{}, draw.Src)
	z := Zone{W: w, H: h}
	final := composite(plate, alpha, z, gen, false)
	for y := inner.Min.Y; y < inner.Max.Y; y++ {
		for x := inner.Min.X; x < inner.Max.X; x++ {
			if final.RGBAAt(x, y) != plate.RGBAAt(x, y) {
				t.Fatalf("jersey changed at %d,%d", x, y)
			}
		}
	}
	if c := final.RGBAAt(w/20, h*3/4); c.R < 200 || c.G > 60 {
		t.Fatalf("arm area not painted: %v", c)
	}
	m, err := png.Decode(bytes.NewReader(maskRect(alpha, z, 592, 800)))
	if err != nil || m.Bounds().Dx() != 592 || m.Bounds().Dy() != 800 {
		t.Fatalf("mask %v %v", m.Bounds(), err)
	}

	// a master cut out by colour (backdrop not exactly flat): refuse, stay in the head zone
	opaque, _ := fakeMaster(w, h, green, false)
	for i := 0; i < len(opaque.Pix); i += 4 * 3 { // camera noise on the backdrop
		if opaque.Pix[i] > 4 {
			opaque.Pix[i] -= 3
		}
	}
	p2, h2, _, _, err := buildPlate(opaque, keyByName("green"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := bodyAlpha(p2, h2); ok {
		t.Fatal("bodyAlpha accepted a noisy backdrop")
	}
}

func TestBodyAlphaSpecks(t *testing.T) {
	const w, h = 600, 800
	master, _ := fakeMaster(w, h, color.RGBA{0x08, 0xF0, 0x10, 0xFF}, true)
	draw.Draw(master, image.Rect(40, 60, 46, 66), &image.Uniform{color.RGBA{0x90, 0x90, 0x90, 0xFF}}, image.Point{}, draw.Src) // residue in the backdrop
	plate, head, _, _, err := buildPlate(master, keyByName("green"))
	if err != nil {
		t.Fatal(err)
	}
	alpha, _, ok := bodyAlpha(plate, head)
	if !ok {
		t.Fatal("refused")
	}
	if a := alpha.GrayAt(43, 63).Y; a < 200 {
		t.Fatalf("speck in the backdrop is kept (alpha %d)", a)
	}
}

func TestBackdropOK(t *testing.T) {
	const w, h = 600, 800
	master, _ := fakeMaster(w, h, color.RGBA{0x08, 0xF0, 0x10, 0xFF}, true)
	plate, alpha, _, _, err := buildPlate(master, keyByName("green"))
	if err != nil {
		t.Fatal(err)
	}
	z := Zone{W: w, H: h}
	fill := func(c color.RGBA) *image.RGBA {
		g := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(g, g.Bounds(), &image.Uniform{c}, image.Point{}, draw.Src)
		return g
	}
	if !backdropOK(plate, alpha, z, fill(color.RGBA{0xC8, 0xC8, 0xCC, 0xFF})) { // a little darker: the tone shift hides it
		t.Fatal("a slightly different grey must pass")
	}
	if backdropOK(plate, alpha, z, fill(color.RGBA{0, 0, 0, 0xFF})) {
		t.Fatal("a black fill around the head must fail")
	}
	// with the tone shift the seam of a slightly darker backdrop disappears
	out := composite(plate, alpha, z, fill(color.RGBA{0xC8, 0xC8, 0xCC, 0xFF}), true)
	if c := out.RGBAAt(w/2, 4); !near(c, studioGrey, 2) {
		t.Fatalf("backdrop above the head after tone shift: %v", c)
	}
}
