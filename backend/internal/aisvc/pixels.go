package aisvc

import (
	"bytes"
	"errors"
	"fmt"
	_ "golang.org/x/image/webp" // player photos and provider answers may come as WebP
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"sort"
)

// Pixel work for the strict kit mode: rotating the kit photo, finding the
// head placeholder of the kit master and compositing a generated head back
// onto the untouched master.

func decodeRGBA(data []byte) (*image.RGBA, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("rasmni o‘qib bo‘lmadi (%s; PNG, JPEG yoki WebP kerak): %w", sniff(data), err)
	}
	return toRGBA(img), nil
}

// sniff names the format of image bytes for error messages.
func sniff(b []byte) string {
	switch {
	case len(b) == 0:
		return "bo‘sh"
	case bytes.HasPrefix(b, []byte("\x89PNG")):
		return "PNG"
	case bytes.HasPrefix(b, []byte{0xFF, 0xD8}):
		return "JPEG"
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "WebP"
	case len(b) >= 12 && string(b[4:8]) == "ftyp":
		return "HEIC/AVIF " + string(b[8:12])
	case bytes.HasPrefix(b, []byte("GIF8")):
		return "GIF"
	}
	n := min(len(b), 16)
	return fmt.Sprintf("%d bayt, boshi %q", len(b), b[:n])
}

func encodePNG(img image.Image) []byte {
	var b bytes.Buffer
	_ = (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, img)
	return b.Bytes()
}

func encodeJPEG(img image.Image, q int) []byte {
	var b bytes.Buffer
	_ = jpeg.Encode(&b, img, &jpeg.Options{Quality: q})
	return b.Bytes()
}

// rotateCW turns the picture clockwise by 0, 90, 180 or 270 degrees.
func rotateCW(src *image.RGBA, deg int) *image.RGBA {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	switch ((deg % 360) + 360) % 360 {
	case 90:
		dst := image.NewRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.SetRGBA(h-1-y, x, src.RGBAAt(x, y))
			}
		}
		return dst
	case 180:
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.SetRGBA(w-1-x, h-1-y, src.RGBAAt(x, y))
			}
		}
		return dst
	case 270:
		dst := image.NewRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.SetRGBA(y, w-1-x, src.RGBAAt(x, y))
			}
		}
		return dst
	}
	return src
}

func cropRGBA(src *image.RGBA, r image.Rectangle) *image.RGBA {
	r = r.Intersect(src.Bounds())
	dst := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := 0; y < r.Dy(); y++ {
		copy(dst.Pix[y*dst.Stride:y*dst.Stride+r.Dx()*4], src.Pix[src.PixOffset(r.Min.X, r.Min.Y+y):])
	}
	return dst
}

// fitWithin scales the picture down so its long side is at most side (never up).
func fitWithin(src *image.RGBA, side int) *image.RGBA {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	m := max(w, h)
	if m <= side {
		return src
	}
	return coverResize(src, max(1, w*side/m), max(1, h*side/m))
}

// ---------- colours ----------

func hsv(c color.RGBA) (h, s, v float64) {
	r, g, b := float64(c.R)/255, float64(c.G)/255, float64(c.B)/255
	mx, mn := math.Max(r, math.Max(g, b)), math.Min(r, math.Min(g, b))
	v = mx
	d := mx - mn
	if mx > 0 {
		s = d / mx
	}
	if d == 0 {
		return 0, s, v
	}
	switch mx {
	case r:
		h = math.Mod((g-b)/d, 6)
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	h *= 60
	if h < 0 {
		h += 360
	}
	return h, s, v
}

// keyColor is the flat colour the kit master's placeholder head is painted in.
type keyColor struct {
	Name string  // word used in the prompt
	Hex  string  // exact colour asked for
	Hue  float64 // degrees
}

var keyColors = []keyColor{{"green", "#00FF00", 120}, {"magenta", "#FF00FF", 300}, {"cyan", "#00FFFF", 180}}

func keyByName(name string) keyColor {
	for _, k := range keyColors {
		if k.Name == name {
			return k
		}
	}
	return keyColors[0]
}

func (k keyColor) match(c color.RGBA) bool {
	h, s, v := hsv(c)
	d := math.Abs(h - k.Hue)
	if d > 180 {
		d = 360 - d
	}
	return d <= 34 && s >= 0.5 && v >= 0.35
}

// pickKey chooses the key colour that the kit itself uses least, so the
// placeholder can never be confused with a logo or the fabric.
func pickKey(kit *image.RGBA) keyColor {
	b := kit.Bounds()
	step := max(1, max(b.Dx(), b.Dy())/400)
	counts := make([]int, len(keyColors))
	for y := b.Min.Y; y < b.Max.Y; y += step {
		for x := b.Min.X; x < b.Max.X; x += step {
			c := kit.RGBAAt(x, y)
			for i, k := range keyColors {
				if k.match(c) {
					counts[i]++
				}
			}
		}
	}
	best := 0
	for i := range counts {
		if counts[i] < counts[best] {
			best = i
		}
	}
	return keyColors[best]
}

// ---------- head zone of the kit master ----------

// Zone is the square of the kit master that is sent to the image model and
// pasted back: the head, the neck and the top of the shoulders.
type Zone struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
	// Face is the expected face width in master pixels (checks the result).
	Face int `json:"face"`
}

func (z Zone) rect() image.Rectangle { return image.Rect(z.X, z.Y, z.X+z.W, z.Y+z.H) }

var errNoPlaceholder = errors.New("etalonda bosh zonasi topilmadi")

// largestBlob keeps the biggest 4-connected group of set pixels.
func largestBlob(m []bool, w, h int) ([]bool, image.Rectangle, int) {
	seen := make([]bool, len(m))
	var best []int
	stack := make([]int, 0, 1024)
	for i := range m {
		if !m[i] || seen[i] {
			continue
		}
		var cur []int
		stack = append(stack[:0], i)
		seen[i] = true
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			cur = append(cur, p)
			x, y := p%w, p/w
			for _, q := range [4]int{p - 1, p + 1, p - w, p + w} {
				if q < 0 || q >= len(m) || seen[q] || !m[q] {
					continue
				}
				if (q == p-1 && x == 0) || (q == p+1 && x == w-1) {
					continue
				}
				_ = y
				seen[q] = true
				stack = append(stack, q)
			}
		}
		if len(cur) > len(best) {
			best = cur
		}
	}
	out := make([]bool, len(m))
	box := image.Rectangle{Min: image.Pt(w, h)}
	for _, p := range best {
		out[p] = true
		x, y := p%w, p/w
		box.Min.X, box.Min.Y = min(box.Min.X, x), min(box.Min.Y, y)
		box.Max.X, box.Max.Y = max(box.Max.X, x+1), max(box.Max.Y, y+1)
	}
	return out, box, len(best)
}

// dilate grows the set pixels by r (square brush).
func dilate(m []bool, w, h, r int) []bool {
	tmp := make([]bool, len(m))
	for y := 0; y < h; y++ { // horizontal pass
		run := -1 << 30
		for x := 0; x < w; x++ {
			if m[y*w+x] {
				run = x
			}
			if x-run <= r {
				tmp[y*w+x] = true
			}
		}
		run = 1 << 30
		for x := w - 1; x >= 0; x-- {
			if m[y*w+x] {
				run = x
			}
			if run-x <= r {
				tmp[y*w+x] = true
			}
		}
	}
	out := make([]bool, len(m))
	for x := 0; x < w; x++ { // vertical pass
		run := -1 << 30
		for y := 0; y < h; y++ {
			if tmp[y*w+x] {
				run = y
			}
			if y-run <= r {
				out[y*w+x] = true
			}
		}
		run = 1 << 30
		for y := h - 1; y >= 0; y-- {
			if tmp[y*w+x] {
				run = y
			}
			if run-y <= r {
				out[y*w+x] = true
			}
		}
	}
	return out
}

// boxBlur softens an 8-bit alpha map (two passes ≈ a triangle kernel).
func boxBlur(a []uint8, w, h, r int) []uint8 {
	if r <= 0 {
		return a
	}
	pass := func(src []uint8) []uint8 {
		tmp := make([]uint8, len(src))
		for y := 0; y < h; y++ {
			sum := 0
			for x := -r; x <= r; x++ {
				sum += int(src[y*w+min(max(x, 0), w-1)])
			}
			for x := 0; x < w; x++ {
				tmp[y*w+x] = uint8(sum / (2*r + 1))
				sum += int(src[y*w+min(x+r+1, w-1)]) - int(src[y*w+max(x-r, 0)])
			}
		}
		out := make([]uint8, len(src))
		for x := 0; x < w; x++ {
			sum := 0
			for y := -r; y <= r; y++ {
				sum += int(tmp[min(max(y, 0), h-1)*w+x])
			}
			for y := 0; y < h; y++ {
				out[y*w+x] = uint8(sum / (2*r + 1))
				sum += int(tmp[min(y+r+1, h-1)*w+x]) - int(tmp[max(y-r, 0)*w+x])
			}
		}
		return out
	}
	return pass(pass(a))
}

// backdrop is the master's background colour, read from the top corners.
func backdrop(img *image.RGBA, k keyColor) color.RGBA {
	b := img.Bounds()
	pw, ph := max(4, b.Dx()/16), max(4, b.Dy()/20)
	var r, g, bl, n int
	for _, x0 := range []int{b.Min.X, b.Max.X - pw} {
		for y := b.Min.Y; y < b.Min.Y+ph; y++ {
			for x := x0; x < x0+pw; x++ {
				c := img.RGBAAt(x, y)
				if k.match(c) {
					continue
				}
				r, g, bl, n = r+int(c.R), g+int(c.G), bl+int(c.B), n+1
			}
		}
	}
	if n == 0 {
		return color.RGBA{0xD3, 0xD3, 0xD6, 0xFF}
	}
	return color.RGBA{uint8(r / n), uint8(g / n), uint8(bl / n), 0xFF}
}

func near(a, b color.RGBA, tol int) bool {
	d := func(x, y uint8) int {
		if x > y {
			return int(x - y)
		}
		return int(y - x)
	}
	return d(a.R, b.R) <= tol && d(a.G, b.G) <= tol && d(a.B, b.B) <= tol
}

// studioGrey is the backdrop of every kit master and finished portrait.
var studioGrey = color.RGBA{0xD3, 0xD3, 0xD6, 0xFF}

// unmul returns the straight (not premultiplied) colour of a pixel.
func unmul(c color.RGBA) color.RGBA {
	if c.A == 0 || c.A == 0xFF {
		return c
	}
	f := func(v uint8) uint8 { return uint8(min(255, int(v)*255/int(c.A))) }
	return color.RGBA{f(c.R), f(c.G), f(c.B), c.A}
}

// buildPlate prepares a generated kit master for per-player work:
//   - plate: the master on the studio backdrop, its key-coloured head replaced
//     by a neutral grey silhouette (what the admin sees and the model later gets);
//   - alpha: where a generated head may replace plate pixels (255 = fully),
//     soft towards the backdrop, zero on every jersey pixel;
//   - zone: the square around the head that is sent to the model.
//
// A master with a transparent background (the normal case) is cut out exactly
// by its own alpha channel. An opaque master is cut out by colour: the
// backdrop is whatever matches the top corners — exact=false tells the caller
// that a kit close to the backdrop colour needs a careful look.
func buildPlate(master *image.RGBA, k keyColor) (plate *image.RGBA, alpha *image.Gray, zone Zone, exact bool, err error) {
	w, h := master.Bounds().Dx(), master.Bounds().Dy()
	clear := 0
	for i := 3; i < len(master.Pix); i += 4 {
		if master.Pix[i] < 128 {
			clear++
		}
	}
	exact = clear > w*h/50

	key := make([]bool, w*h)
	for y := 0; y < h*3/4; y++ { // the head is never in the bottom quarter
		for x := 0; x < w; x++ {
			c := master.RGBAAt(x, y)
			key[y*w+x] = c.A >= 128 && k.match(unmul(c))
		}
	}
	head, box, area := largestBlob(key, w, h)
	if area < w*h/90 || area > w*h*2/5 || box.Dy() < h/8 {
		return nil, nil, Zone{}, exact, errNoPlaceholder
	}
	head = dilate(head, w, h, 3) // swallow the anti-aliased rim of the key colour
	arms := armPlaceholders(master, k, head, w, h)

	// the plate: subject over the studio backdrop
	plate = image.NewRGBA(master.Bounds())
	bg := studioGrey
	if !exact {
		bg = backdrop(master, k)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := master.RGBAAt(x, y)
			if c.A < 0xFF {
				inv := 255 - int(c.A) // c is premultiplied
				c = color.RGBA{uint8(int(c.R) + int(bg.R)*inv/255), uint8(int(c.G) + int(bg.G)*inv/255), uint8(int(c.B) + int(bg.B)*inv/255), 0xFF}
			}
			plate.SetRGBA(x, y, c)
		}
	}
	sil := color.RGBA{uint8(int(bg.R) * 78 / 100), uint8(int(bg.G) * 78 / 100), uint8(int(bg.B) * 78 / 100), 0xFF}
	for i := range head {
		if head[i] || arms[i] {
			plate.SetRGBA(i%w, i/w, sil)
		}
	}

	// editable area: the head itself plus the backdrop around it (room for hair and ears)
	area2 := image.Rect(box.Min.X-box.Dx()*45/100, box.Min.Y-box.Dy()*35/100, box.Max.X+box.Dx()*45/100, box.Max.Y+3).Intersect(master.Bounds())
	edit := make([]bool, w*h)
	if exact {
		for y := area2.Min.Y; y < area2.Max.Y; y++ {
			for x := area2.Min.X; x < area2.Max.X; x++ {
				edit[y*w+x] = head[y*w+x] || master.RGBAAt(x, y).A < 128
			}
		}
	} else {
		queue := make([]int, 0, area*2)
		for i, v := range head {
			if v {
				edit[i] = true
				queue = append(queue, i)
			}
		}
		for len(queue) > 0 {
			p := queue[len(queue)-1]
			queue = queue[:len(queue)-1]
			x, y := p%w, p/w
			for _, d := range [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
				nx, ny := x+d[0], y+d[1]
				if !image.Pt(nx, ny).In(area2) {
					continue
				}
				q := ny*w + nx
				if edit[q] || !near(master.RGBAAt(nx, ny), bg, 26) {
					continue
				}
				edit[q] = true
				queue = append(queue, q)
			}
		}
	}

	raw := make([]uint8, w*h)
	for i, v := range edit {
		if v {
			raw[i] = 255
		}
	}
	soft := boxBlur(raw, w, h, 2)
	alpha = image.NewGray(image.Rect(0, 0, w, h))
	const ramp = 40 // fade to the plate's own backdrop at the sides and top of the area
	for y := area2.Min.Y; y < area2.Max.Y; y++ {
		for x := area2.Min.X; x < area2.Max.X; x++ {
			if !edit[y*w+x] { // jersey: never replaced
				continue
			}
			a := int(soft[y*w+x])
			if head[y*w+x] { // the silhouette must disappear completely
				a = 255
			}
			edge := min(x-area2.Min.X, area2.Max.X-1-x)
			if area2.Min.Y > 0 {
				edge = min(edge, y-area2.Min.Y)
			}
			if edge < ramp && !head[y*w+x] {
				a = a * edge / ramp
			}
			alpha.SetGray(x, y, color.Gray{Y: uint8(a)})
		}
	}

	// bare arms below the sleeves (masters made with arm placeholders): editable too,
	// with a little backdrop around them; the jersey stays locked
	grow := dilate(arms, w, h, 14)
	ed := make([]uint8, w*h)
	for i, g := range grow {
		if !g {
			continue
		}
		c := master.RGBAAt(i%w, i/w)
		if arms[i] || (exact && c.A < 128) || (!exact && near(c, bg, 26)) {
			ed[i] = 255
		}
	}
	softArms := boxBlur(ed, w, h, 2)
	for i := range ed {
		if ed[i] == 0 {
			continue
		}
		a := softArms[i]
		if arms[i] {
			a = 255
		}
		if a > alpha.Pix[i] {
			alpha.Pix[i] = a
		}
	}

	// square around the head with the shoulders below it
	// (a multiple of 16 and at least 816 px, so the model can paint it 1:1)
	side := max(area2.Dx(), area2.Dy()*128/100, 816)
	side = (side + 15) / 16 * 16
	if m := min(w, h); side > m {
		side = m
	}
	cx := (box.Min.X + box.Max.X) / 2
	zx := min(max(cx-side/2, 0), w-side)
	zy := min(max(area2.Min.Y, 0), h-side)
	zone = Zone{X: zx, Y: zy, W: side, H: side, Face: box.Dx() * 62 / 100}
	return plate, alpha, zone, exact, nil
}

// armPlaceholders finds the bare arms the master shows in the key colour: every
// key-coloured blob outside the head that is not a speck. Older masters have none.
func armPlaceholders(master *image.RGBA, k keyColor, head []bool, w, h int) []bool {
	key := make([]bool, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*w + x
			c := master.RGBAAt(x, y)
			key[i] = !head[i] && c.A >= 128 && k.match(unmul(c))
		}
	}
	out := make([]bool, w*h)
	for {
		blob, _, n := largestBlob(key, w, h)
		if n < w*h/2500 {
			break
		}
		for i, v := range blob {
			if v {
				out[i], key[i] = true, false
			}
		}
	}
	return dilate(out, w, h, 2) // the anti-aliased rim of the key colour
}

// maskPNG is the OpenAI edit mask for the zone, size×size: transparent where the head may be painted.
func maskPNG(alpha *image.Gray, z Zone, size int) []byte {
	m := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		sy := z.Y + y*z.H/size
		for x := 0; x < size; x++ {
			sx := z.X + x*z.W/size
			a := uint8(255)
			if alpha.GrayAt(sx, sy).Y >= 128 {
				a = 0
			}
			m.SetNRGBA(x, y, color.NRGBA{0, 0, 0, a})
		}
	}
	return encodePNG(m)
}

// backdropShift measures how far the generated backdrop is from the plate's:
// the median difference over the faded rim of the editable area, where both
// pictures show nothing but backdrop. Applied to the generated zone it hides
// a slightly lighter or darker studio grey.
func backdropShift(plate *image.RGBA, alpha *image.Gray, z Zone, gen *image.RGBA) [3]int {
	d, _ := backdropDiff(plate, alpha, z, gen)
	for i := range d {
		d[i] = min(max(d[i], -28), 28)
	}
	return d
}

// backdropDiff is the median plate−gen difference over the soft rim of the
// editable area, where both pictures should show the studio backdrop. ok is
// false when the rim is too small to measure.
func backdropDiff(plate *image.RGBA, alpha *image.Gray, z Zone, gen *image.RGBA) (out [3]int, ok bool) {
	var d [3][]int
	r := z.rect().Intersect(plate.Bounds())
	for y := r.Min.Y; y < r.Max.Y; y += 2 {
		for x := r.Min.X; x < r.Max.X; x += 2 {
			if a := alpha.GrayAt(x, y).Y; a < 24 || a > 200 {
				continue
			}
			p, g := plate.RGBAAt(x, y), gen.RGBAAt(x-z.X, y-z.Y)
			d[0], d[1], d[2] = append(d[0], int(p.R)-int(g.R)), append(d[1], int(p.G)-int(g.G)), append(d[2], int(p.B)-int(g.B))
		}
	}
	if len(d[0]) < 200 {
		return out, false
	}
	for i := range d {
		sort.Ints(d[i])
		out[i] = d[i][len(d[i])/2]
	}
	return out, true
}

// backdropOK reports whether the model painted the studio backdrop inside the
// editable area. A black, transparent or coloured fill fails: no tone shift hides it.
func backdropOK(plate *image.RGBA, alpha *image.Gray, z Zone, gen *image.RGBA) bool {
	d, ok := backdropDiff(plate, alpha, z, gen)
	if !ok {
		return true
	}
	for _, v := range d {
		if v > 40 || v < -40 {
			return false
		}
	}
	return true
}

// composite pastes the generated zone (any size) onto a copy of the plate,
// weighted by alpha. Everything the alpha does not cover stays the plate's pixel.
// tone: equalise the backdrop tone of gen with the plate first (off when the
// model repainted the whole backdrop, so there is no seam to hide).
func composite(plate *image.RGBA, alpha *image.Gray, z Zone, gen *image.RGBA, tone bool) *image.RGBA {
	out := image.NewRGBA(plate.Bounds())
	copy(out.Pix, plate.Pix)
	if gen.Bounds().Dx() != z.W || gen.Bounds().Dy() != z.H {
		gen = stretch(gen, z.W, z.H)
	}
	if s := backdropShift(plate, alpha, z, gen); tone && s != [3]int{} {
		adj := image.NewRGBA(gen.Bounds())
		for i := 0; i < len(gen.Pix); i += 4 {
			for c := 0; c < 3; c++ {
				adj.Pix[i+c] = uint8(min(max(int(gen.Pix[i+c])+s[c], 0), 255))
			}
			adj.Pix[i+3] = 0xFF
		}
		gen = adj
	}
	r := z.rect().Intersect(plate.Bounds())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			a := int(alpha.GrayAt(x, y).Y)
			if a == 0 {
				continue
			}
			p, g := plate.RGBAAt(x, y), gen.RGBAAt(x-z.X, y-z.Y)
			mix := func(u, v uint8) uint8 { return uint8((int(u)*(255-a) + int(v)*a + 127) / 255) }
			out.SetRGBA(x, y, color.RGBA{mix(p.R, g.R), mix(p.G, g.G), mix(p.B, g.B), 0xFF})
		}
	}
	return out
}

func decodeNRGBA(data []byte) (*image.NRGBA, error) {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if n, ok := img.(*image.NRGBA); ok {
		return n, nil
	}
	b := img.Bounds()
	n := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			n.Set(x, y, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return n, nil
}

// bodyAlpha widens the editable area from the head zone to everything that is not
// the jersey: head, neck, both arms and the backdrop. It is read from the stored
// plate (the jersey over a flat backdrop) and the head alpha, so masters approved
// before this change keep working. The jersey stays 0 except a 2 px rim that is
// blended, so painted skin meets the fabric without a grey seam.
// It also returns the template for the model: the plate with the mannequin
// silhouette wiped back to the backdrop, so the model draws a real neck.
// ok is false when the backdrop is not exactly flat (a master cut out by colour):
// then the jersey cannot be told from a light-grey backdrop safely and the caller
// keeps to the head zone.
func bodyAlpha(plate *image.RGBA, head *image.Gray) (alpha *image.Gray, tmpl *image.RGBA, ok bool) {
	w, h := plate.Bounds().Dx(), plate.Bounds().Dy()
	bg := borderTone(plate)
	sil := color.RGBA{uint8(int(bg.R) * 78 / 100), uint8(int(bg.G) * 78 / 100), uint8(int(bg.B) * 78 / 100), 0xFF}

	// a master cut out by its own alpha sits on an exactly flat backdrop
	flat, all := 0, 0
	for x := 0; x < w; x += 2 {
		for _, y := range []int{0, 1} {
			all++
			if plate.RGBAAt(x, y) == bg {
				flat++
			}
		}
	}
	if flat*100 < all*95 {
		return nil, nil, false
	}

	free := make([]bool, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*w + x
			c := plate.RGBAAt(x, y)
			free[i] = head.Pix[head.PixOffset(x, y)] > 0 || c == bg || near(c, sil, 1)
		}
	}
	// keep free components that touch the frame or the head, and larger
	// pockets, e.g. between a sleeve and the body
	edit := make([]bool, w*h)
	seen := make([]bool, w*h)
	var comp []int
	for s := range free {
		if !free[s] || seen[s] {
			continue
		}
		comp = comp[:0]
		keep := false
		stack := []int{s}
		seen[s] = true
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			comp = append(comp, p)
			x, y := p%w, p/w
			if x == 0 || y == 0 || x == w-1 || y == h-1 || head.Pix[head.PixOffset(x, y)] > 0 {
				keep = true
			}
			for _, d := range [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
				nx, ny := x+d[0], y+d[1]
				if nx < 0 || ny < 0 || nx >= w || ny >= h {
					continue
				}
				q := ny*w + nx
				if free[q] && !seen[q] {
					seen[q] = true
					stack = append(stack, q)
				}
			}
		}
		if keep || len(comp) >= w*h/400 {
			for _, p := range comp {
				edit[p] = true
			}
		}
	}

	// the jersey is one piece: specks of master residue in the backdrop are repainted
	solid := make([]bool, w*h)
	for i, v := range edit {
		solid[i] = !v
	}
	if piece, _, n := largestBlob(solid, w, h); n > 0 {
		for i, v := range solid {
			if v && !piece[i] {
				edit[i] = true
			}
		}
	}

	grown := dilate(edit, w, h, 2)
	core := make([]uint8, w*h)
	for i, v := range grown {
		if !v {
			core[i] = 255
		}
	}
	soft := boxBlur(core, w, h, 1)
	alpha = image.NewGray(image.Rect(0, 0, w, h))
	for i := range alpha.Pix {
		if core[i] == 255 { // jersey: never touched
			continue
		}
		alpha.Pix[i] = 255 - soft[i]
	}

	tmpl = image.NewRGBA(plate.Bounds())
	copy(tmpl.Pix, plate.Pix)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if head.Pix[head.PixOffset(x, y)] > 0 && near(plate.RGBAAt(x, y), sil, 1) {
				tmpl.SetRGBA(x, y, bg)
			}
		}
	}
	return alpha, tmpl, true
}

// borderTone is the median colour of the top row of the plate: the backdrop.
func borderTone(img *image.RGBA) color.RGBA {
	b := img.Bounds()
	var r, g, bl []int
	for x := b.Min.X; x < b.Max.X; x++ {
		for y := b.Min.Y; y < b.Min.Y+3 && y < b.Max.Y; y++ {
			c := img.RGBAAt(x, y)
			r, g, bl = append(r, int(c.R)), append(g, int(c.G)), append(bl, int(c.B))
		}
	}
	if len(r) == 0 {
		return studioGrey
	}
	sort.Ints(r)
	sort.Ints(g)
	sort.Ints(bl)
	m := len(r) / 2
	return color.RGBA{uint8(r[m]), uint8(g[m]), uint8(bl[m]), 0xFF}
}

// maskRect is the OpenAI edit mask for zone z painted at w×h: transparent where the model may paint.
func maskRect(alpha *image.Gray, z Zone, w, h int) []byte {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		sy := z.Y + y*z.H/h
		for x := 0; x < w; x++ {
			sx := z.X + x*z.W/w
			a := uint8(255)
			if alpha.GrayAt(sx, sy).Y >= 128 {
				a = 0
			}
			m.SetNRGBA(x, y, color.NRGBA{0, 0, 0, a})
		}
	}
	return encodePNG(m)
}

// stretch scales img to exactly w×h (aspect not kept).
func stretch(img image.Image, w, h int) *image.RGBA {
	src := toRGBA(img)
	sw, sh := float64(src.Bounds().Dx()), float64(src.Bounds().Dy())
	if int(sw) == w && int(sh) == h {
		return src
	}
	sx, sy := sw/float64(w), sh/float64(h)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			fx, fy := float64(x)*sx, float64(y)*sy
			var c color.RGBA
			if sx > 1 || sy > 1 {
				c = boxAvg(src, fx, fy, max(sx, sy))
			} else {
				c = bilinear(src, fx+sx/2-0.5, fy+sy/2-0.5)
			}
			dst.SetRGBA(x, y, c)
		}
	}
	return dst
}
