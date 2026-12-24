package screen

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func makeTestPNG(t *testing.T, w, h int, bg color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, bg)
		}
	}
	b, err := EncodePNG(img)
	if err != nil {
		t.Fatalf("EncodePNG failed: %v", err)
	}
	return b
}

func TestHasChanged(t *testing.T) {
	red := makeTestPNG(t, 320, 180, color.RGBA{R: 220, G: 30, B: 30, A: 255})
	redCopy := makeTestPNG(t, 320, 180, color.RGBA{R: 220, G: 30, B: 30, A: 255})
	blue := makeTestPNG(t, 320, 180, color.RGBA{R: 30, G: 80, B: 220, A: 255})

	if HasChanged(nil, nil) {
		t.Fatal("expected nil vs nil to be unchanged")
	}
	if !HasChanged(nil, red) {
		t.Fatal("expected nil vs non-empty to be changed")
	}
	if HasChanged(red, redCopy) {
		t.Fatal("expected identical PNGs to be unchanged")
	}
	if !HasChanged(red, blue) {
		t.Fatal("expected different PNGs to be changed")
	}
}

func TestDownscalePNG_4KTo1280(t *testing.T) {
	uhd := makeTestPNG(t, 3840, 2160, color.RGBA{R: 40, G: 120, B: 200, A: 255})
	scaledBytes, err := DownscalePNG(uhd, 1280)
	if err != nil {
		t.Fatalf("DownscalePNG failed: %v", err)
	}

	cfg, err := png.DecodeConfig(bytes.NewReader(scaledBytes))
	if err != nil {
		t.Fatalf("DecodeConfig failed: %v", err)
	}
	if cfg.Width != 1280 || cfg.Height != 720 {
		t.Fatalf("expected 1280x720, got %dx%d", cfg.Width, cfg.Height)
	}
}

func TestDownscalePNG_SmallUnchanged(t *testing.T) {
	small := makeTestPNG(t, 800, 600, color.RGBA{R: 100, G: 100, B: 100, A: 255})
	scaledBytes, err := DownscalePNG(small, 1280)
	if err != nil {
		t.Fatalf("DownscalePNG failed: %v", err)
	}

	cfg, err := png.DecodeConfig(bytes.NewReader(scaledBytes))
	if err != nil {
		t.Fatalf("DecodeConfig failed: %v", err)
	}
	if cfg.Width != 800 || cfg.Height != 600 {
		t.Fatalf("expected 800x600, got %dx%d", cfg.Width, cfg.Height)
	}
}

func TestAnnotateSoM(t *testing.T) {
	base := makeTestPNG(t, 640, 480, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	elements := []Element{
		{Role: "button", Name: "Submit", X: 50, Y: 60, Width: 120, Height: 40},
		{Role: "entry", Name: "Search", X: 250, Y: 100, Width: 200, Height: 32},
		{Role: "invalid", Name: "Zero", X: 10, Y: 10, Width: 0, Height: 0},
		{Role: "offscreen", Name: "Far", X: 2000, Y: 2000, Width: 50, Height: 50},
	}

	annotated, err := AnnotateSoM(base, elements)
	if err != nil {
		t.Fatalf("AnnotateSoM failed: %v", err)
	}

	img, err := png.Decode(bytes.NewReader(annotated))
	if err != nil {
		t.Fatalf("png.Decode failed: %v", err)
	}
	if img.Bounds().Dx() != 640 || img.Bounds().Dy() != 480 {
		t.Fatalf("unexpected dimensions: %v", img.Bounds())
	}
	if bytes.Equal(base, annotated) {
		t.Fatal("expected annotated PNG to differ from base PNG")
	}

	// Verify bounding box border pixel at (50, 60) was drawn (no longer pure white).
	r, g, b, _ := img.At(50, 60).RGBA()
	if r == 0xffff && g == 0xffff && b == 0xffff {
		t.Fatal("expected bounding box border at (50, 60) to be drawn")
	}
}
