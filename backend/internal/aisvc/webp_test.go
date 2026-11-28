package aisvc

import (
	"os"
	"strings"
	"testing"
)

func TestDecodeWebP(t *testing.T) {
	for _, f := range []string{"testdata/red.webp", "testdata/red_lossless.webp"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		img, err := decodeRGBA(b)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if c := img.RGBAAt(20, 15); img.Bounds().Dx() != 40 || c.R < 180 || c.G > 60 {
			t.Fatalf("%s: %v %v", f, img.Bounds(), c)
		}
	}
	if _, err := decodeRGBA([]byte("<html>oops</html>")); err == nil || !strings.Contains(err.Error(), "boshi") {
		t.Fatalf("unknown bytes must be named in the error: %v", err)
	}
}
