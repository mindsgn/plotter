package raster

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/mindsgn/plotter/internal/geom"
)

func gradient(w, h int) image.Image {
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetGray(x, y, color.Gray{Y: uint8(255 * x / (w - 1))})
		}
	}
	return img
}

func TestConvertAllModesStayInBox(t *testing.T) {
	var buf bytes.Buffer
	_ = png.Encode(&buf, gradient(64, 32))
	for _, m := range Modes() {
		ps, err := Convert(buf.Bytes(), Options{Mode: Mode(m), W: 100, H: 100, Spacing: 2})
		if err != nil || len(ps) == 0 {
			t.Fatalf("%s: %v (%d)", m, err, len(ps))
		}
		r, _ := geom.BoundsOf(ps)
		if r.Min.X < -1 || r.Max.X > 101 || r.Min.Y < -1 || r.Max.Y > 101 {
			t.Errorf("%s out of box: %v", m, r)
		}
	}
}

func TestWhiteImageDrawsNothingForStipple(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 10, 10))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	ps, _ := FromImage(img, Options{Mode: Stipple, W: 50, H: 50})
	if len(ps) != 0 {
		t.Fatalf("white should be blank, got %d strokes", len(ps))
	}
}

func TestErrors(t *testing.T) {
	if _, err := Convert([]byte("nope"), Options{W: 1, H: 1}); err == nil {
		t.Error("garbage data")
	}
	if _, err := FromImage(gradient(4, 4), Options{}); err == nil {
		t.Error("zero target")
	}
}
