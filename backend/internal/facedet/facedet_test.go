package facedet

import (
	"image"
	"image/color"
	"testing"
)

// The embedded cascade loads, and a picture without a face yields no faces.
func TestDetectNoFace(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 400, 300))
	for y := 0; y < 300; y++ {
		for x := 0; x < 400; x++ {
			v := uint8(120)
			if (x/40+y/30)%2 == 0 { // a checkerboard: plenty of edges, no face
				v = 220
			}
			img.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}
	faces, err := Detect(img)
	if err != nil {
		t.Fatal(err)
	}
	if len(faces) != 0 {
		t.Fatalf("faces on a checkerboard: %+v", faces)
	}
	if f, err := Detect(image.NewRGBA(image.Rect(0, 0, 10, 10))); err != nil || f != nil {
		t.Fatalf("tiny image: %v %v", f, err)
	}
}
