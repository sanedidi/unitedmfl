package aisvc

import (
	"image"
	"image/color"
	"image/draw"
	"testing"
)

// fakeMaster draws a kit master: grey backdrop, a patterned jersey with a
// «logo», and a key-coloured head and neck coming out of the collar.
func fakeMaster(w, h int, k color.RGBA, transparent bool) (*image.RGBA, image.Rectangle) {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	if !transparent {
		draw.Draw(img, img.Bounds(), &image.Uniform{color.RGBA{0xD3, 0xD3, 0xD6, 0xFF}}, image.Point{}, draw.Src)
	}
	jersey := image.Rect(w/10, h/2, w*9/10, h)
	for y := jersey.Min.Y; y < jersey.Max.Y; y++ {
		for x := jersey.Min.X; x < jersey.Max.X; x++ {
			c := color.RGBA{0xF4, 0xF3, 0xF0, 0xFF}
			if (x/23+y/17)%3 == 0 {
				c = color.RGBA{0x8E, 0x90, 0x94, 0xFF}
				if transparent { // light grey, as close to the studio backdrop as a kit can get
					c = color.RGBA{0xD0, 0xD1, 0xD4, 0xFF}
				}
			}
			img.SetRGBA(x, y, c)
		}
	}
	draw.Draw(img, image.Rect(w*3/10, h*6/10, w*7/10, h*65/100), &image.Uniform{color.RGBA{0xB4, 0x23, 0x9C, 0xFF}}, image.Point{}, draw.Src) // magenta logo
	cx, cy, rx, ry := w/2, h*28/100, w*16/100, h*15/100
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx, dy := float64(x-cx)/float64(rx), float64(y-cy)/float64(ry)
			neck := x > cx-w*7/100 && x < cx+w*7/100 && y >= cy && y < jersey.Min.Y+h*3/100
			if dx*dx+dy*dy <= 1 || neck {
				img.SetRGBA(x, y, k)
			}
		}
	}
	return img, jersey
}

func TestBuildPlateAndComposite(t *testing.T) {
	t.Run("transparent master", func(t *testing.T) { plateAndComposite(t, true) })
	t.Run("opaque master", func(t *testing.T) { plateAndComposite(t, false) })
}

func plateAndComposite(t *testing.T, transparent bool) {
	const w, h = 600, 800
	green := color.RGBA{0x08, 0xF0, 0x10, 0xFF}
	master, jersey := fakeMaster(w, h, green, transparent)
	// the kit photo has magenta but no green: green is the free key colour
	kitOnly := image.NewRGBA(image.Rect(0, 0, 100, 100))
	draw.Draw(kitOnly, kitOnly.Bounds(), &image.Uniform{color.RGBA{0xB4, 0x23, 0x9C, 0xFF}}, image.Point{}, draw.Src)
	if got := pickKey(kitOnly).Name; got != "green" {
		t.Fatalf("pickKey on a magenta kit = %q, want green", got)
	}
	plate, alpha, zone, exact, err := buildPlate(master, keyByName("green"))
	if err != nil {
		t.Fatal(err)
	}
	if exact != transparent {
		t.Fatalf("exact = %v for transparent = %v", exact, transparent)
	}
	if c := plate.RGBAAt(2, 2); c.A != 0xFF || !near(c, studioGrey, 2) {
		t.Fatalf("plate backdrop = %v", c)
	}
	if !zone.rect().In(master.Bounds()) || zone.W != zone.H || zone.Face <= 0 {
		t.Fatalf("zone %+v", zone)
	}
	if zone.Y+zone.H < jersey.Min.Y+10 {
		t.Fatalf("zone %+v does not reach the shoulders (jersey starts at %d)", zone, jersey.Min.Y)
	}
	key := keyByName("green")
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if key.match(plate.RGBAAt(x, y)) {
				t.Fatalf("key colour left in the plate at %d,%d", x, y)
			}
		}
	}
	if a := alpha.GrayAt(w/2, h*28/100).Y; a != 255 {
		t.Fatalf("alpha in the head centre = %d, want 255", a)
	}
	// «generated» zone: solid red. Jersey pixels must come out untouched.
	gen := image.NewRGBA(image.Rect(0, 0, zone.W, zone.H))
	draw.Draw(gen, gen.Bounds(), &image.Uniform{color.RGBA{0xFF, 0, 0, 0xFF}}, image.Point{}, draw.Src)
	out := composite(plate, alpha, zone, gen, true)
	neckX0, neckX1 := w/2-w*7/100-4, w/2+w*7/100+4
	changed := 0
	for y := jersey.Min.Y; y < jersey.Max.Y; y++ {
		for x := jersey.Min.X; x < jersey.Max.X; x++ {
			if x >= neckX0 && x <= neckX1 && y < jersey.Min.Y+h*3/100+4 {
				continue // the neck (and its 3 px rim) lies over the collar
			}
			if out.RGBAAt(x, y) != plate.RGBAAt(x, y) || plate.RGBAAt(x, y) != master.RGBAAt(x, y) {
				changed++
			}
		}
	}
	if changed != 0 {
		t.Fatalf("%d jersey pixels changed by the composite", changed)
	}
	if c := out.RGBAAt(w/2, h*28/100); c.R < 200 || c.G > 60 { // the backdrop tone shift moves it a little
		t.Fatalf("head centre = %v, want the generated pixel", c)
	}
	if c := out.RGBAAt(3, h-3); c != plate.RGBAAt(3, h-3) {
		t.Fatalf("corner changed: %v", c)
	}
	// the edit mask is transparent exactly where the head goes
	mask, err := decodeNRGBA(maskPNG(alpha, zone, 256))
	if err != nil {
		t.Fatal(err)
	}
	hx, hy := (w/2-zone.X)*256/zone.W, (h*28/100-zone.Y)*256/zone.H
	if mask.NRGBAAt(hx, hy).A != 0 || mask.NRGBAAt(128, 250).A != 255 {
		t.Fatalf("mask alpha: head %d, shoulders %d", mask.NRGBAAt(hx, hy).A, mask.NRGBAAt(128, 250).A)
	}
}

func TestBuildPlateNoHead(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 300, 400))
	draw.Draw(img, img.Bounds(), &image.Uniform{color.RGBA{0xD3, 0xD3, 0xD6, 0xFF}}, image.Point{}, draw.Src)
	if _, _, _, _, err := buildPlate(img, keyByName("green")); err == nil {
		t.Fatal("want an error when the master has no key-coloured head")
	}
}

func TestRotateCW(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 3, 2))
	src.SetRGBA(0, 0, color.RGBA{1, 0, 0, 255}) // top-left
	r := rotateCW(src, 90)
	if r.Bounds().Dx() != 2 || r.Bounds().Dy() != 3 || r.RGBAAt(1, 0).R != 1 {
		t.Fatalf("90°: %v, top-right = %v", r.Bounds(), r.RGBAAt(1, 0))
	}
	if r := rotateCW(src, 180); r.RGBAAt(2, 1).R != 1 {
		t.Fatal("180°")
	}
	if r := rotateCW(src, 270); r.RGBAAt(0, 2).R != 1 {
		t.Fatal("270°")
	}
}

func TestOpenAIQualityAndDowngrade(t *testing.T) {
	for _, c := range []struct{ model, q, want string }{
		{"gpt-image-2.6-sunburst", "max", "max"}, {"gpt-image-2.5-flare", "xhigh", "xhigh"},
		{"gpt-image-2", "max", "high"}, {"gpt-image-2-2026-04-21", "xhigh", "high"}, {"gpt-image-1.5", "max", "high"}, {"gpt-image-2.5-sunburst", "high", "high"},
	} {
		if got := openAIQuality(c.model, c.q); got != c.want {
			t.Errorf("openAIQuality(%s, %s) = %s, want %s", c.model, c.q, got, c.want)
		}
	}
	job := ImageJob{Quality: "max", Complexity: "low", OutputFormat: "jpeg", Mask: []byte{1}}
	for _, msg := range []string{"Unknown parameter: 'complexity'.", "Invalid value for quality", "output_format jpeg is not supported", "mask must be a PNG"} {
		if downgrade(&job, msg) == "" {
			t.Fatalf("no downgrade for %q", msg)
		}
	}
	if job.Complexity != "" || job.Quality != "high" || job.OutputFormat != "" || job.Mask != nil {
		t.Fatalf("after downgrades: %+v", job)
	}
	if downgrade(&job, "Billing hard limit reached") != "" {
		t.Fatal("unrelated 400 must not be retried")
	}
}
