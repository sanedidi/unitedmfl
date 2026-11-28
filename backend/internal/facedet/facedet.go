// Package facedet finds frontal faces in a photo without any AI call.
// The detector is the pure-Go Pigo cascade (pigo.go, MIT) with its
// «facefinder» model embedded; nothing leaves the server.
package facedet

import (
	_ "embed"
	"image"
	"sort"
	"sync"
)

//go:embed facefinder
var cascade []byte

// Face is one detected face: centre and diameter in source pixels.
type Face struct {
	X, Y, Size int
	Q          float32 // detection score; higher is more certain
}

var (
	once   sync.Once
	clf    *Pigo
	clfErr error
)

const (
	scanSide = 640 // the photo is scanned at this size (long side)
	minQ     = 6.0 // detections below this are noise
)

// Detect returns the faces in img, most certain first.
func Detect(img image.Image) ([]Face, error) {
	once.Do(func() { clf, clfErr = NewPigo().Unpack(cascade) })
	if clfErr != nil {
		return nil, clfErr
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 32 || h < 32 {
		return nil, nil
	}
	scale := 1.0
	if m := max(w, h); m > scanSide {
		scale = float64(m) / scanSide
	}
	gw, gh := int(float64(w)/scale), int(float64(h)/scale)
	pix := gray(img, gw, gh, scale)
	short := min(gw, gh)
	dets := clf.RunCascade(CascadeParams{
		MinSize: max(28, short/10), MaxSize: short, ShiftFactor: 0.1, ScaleFactor: 1.1,
		ImageParams: ImageParams{Pixels: pix, Rows: gh, Cols: gw, Dim: gw},
	}, 0)
	dets = clf.ClusterDetections(dets, 0.2)
	var out []Face
	for _, d := range dets {
		if d.Q < minQ {
			continue
		}
		out = append(out, Face{X: int(float64(d.Col) * scale), Y: int(float64(d.Row) * scale), Size: int(float64(d.Scale) * scale), Q: d.Q})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Q > out[j].Q })
	// weak hits next to a strong one are usually patterns on clothes or posters
	if len(out) > 1 {
		keep := out[:1]
		for _, f := range out[1:] {
			if f.Q >= out[0].Q*0.35 && f.Size*3 >= out[0].Size {
				keep = append(keep, f)
			}
		}
		out = keep
	}
	return out, nil
}

// gray samples img down to gw×gh as 8-bit luminance (box average).
func gray(img image.Image, gw, gh int, scale float64) []uint8 {
	b := img.Bounds()
	out := make([]uint8, gw*gh)
	step := int(scale)
	if step < 1 {
		step = 1
	}
	for y := 0; y < gh; y++ {
		sy := b.Min.Y + int(float64(y)*scale)
		for x := 0; x < gw; x++ {
			sx := b.Min.X + int(float64(x)*scale)
			var sum, n uint32
			for dy := 0; dy < step; dy += max(1, step/2) {
				for dx := 0; dx < step; dx += max(1, step/2) {
					px, py := sx+dx, sy+dy
					if px >= b.Max.X || py >= b.Max.Y {
						continue
					}
					r, g, bl, _ := img.At(px, py).RGBA()
					sum += (299*(r>>8) + 587*(g>>8) + 114*(bl>>8)) / 1000
					n++
				}
			}
			if n > 0 {
				out[y*gw+x] = uint8(sum / n)
			}
		}
	}
	return out
}
