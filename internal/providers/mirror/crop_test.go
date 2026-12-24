package mirror

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

func makeTestJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 42, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("encode test jpeg: %v", err)
	}
	return buf.Bytes()
}

func TestParseCropParam(t *testing.T) {
	t.Parallel()

	rect, err := ParseCropParam("")
	if err != nil || rect != (CropRect{}) {
		t.Fatalf("empty ParseCropParam = (%+v, %v), want zero nil", rect, err)
	}

	rect, err = ParseCropParam("10,20,320,240")
	if err != nil {
		t.Fatalf("valid ParseCropParam failed: %v", err)
	}
	if rect != (CropRect{X: 10, Y: 20, W: 320, H: 240}) {
		t.Fatalf("unexpected rect: %+v", rect)
	}

	bad := []string{
		"10,20,320",
		"10,20,320,240,5",
		"a,20,320,240",
		"-1,20,320,240",
		"10,-5,320,240",
		"10,20,15,240",
		"10,20,320,15",
		"10,20,3841,240",
		"10,20,320,2161",
	}
	for _, raw := range bad {
		if _, err := ParseCropParam(raw); err == nil {
			t.Errorf("expected ParseCropParam(%q) to fail", raw)
		}
	}
}

func TestCropJPEG(t *testing.T) {
	t.Parallel()

	src := makeTestJPEG(t, 200, 120)

	out, err := CropJPEG(src, CropRect{X: 20, Y: 10, W: 80, H: 60}, 85)
	if err != nil {
		t.Fatalf("CropJPEG failed: %v", err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("DecodeConfig failed: %v", err)
	}
	if cfg.Width != 80 || cfg.Height != 60 {
		t.Fatalf("cropped dims = %dx%d, want 80x60", cfg.Width, cfg.Height)
	}

	// Clamped intersection when width/height extends past right/bottom edge.
	clamped, err := CropJPEG(src, CropRect{X: 150, Y: 80, W: 100, H: 100}, 80)
	if err != nil {
		t.Fatalf("clamped CropJPEG failed: %v", err)
	}
	cfg, err = jpeg.DecodeConfig(bytes.NewReader(clamped))
	if err != nil {
		t.Fatalf("DecodeConfig clamped failed: %v", err)
	}
	if cfg.Width != 50 || cfg.Height != 40 {
		t.Fatalf("clamped dims = %dx%d, want 50x40", cfg.Width, cfg.Height)
	}

	// Out-of-bounds origin must be rejected.
	if _, err := CropJPEG(src, CropRect{X: 200, Y: 0, W: 32, H: 32}, 80); err == nil {
		t.Fatal("expected out-of-bounds X origin to fail")
	}
	if _, err := CropJPEG(src, CropRect{X: 0, Y: 120, W: 32, H: 32}, 80); err == nil {
		t.Fatal("expected out-of-bounds Y origin to fail")
	}
}

func TestNormalizeOfferCropValidation(t *testing.T) {
	t.Parallel()

	_, err := normalizeAndValidateOffer(WebRTCOfferRequest{
		Type: "offer",
		SDP:  "v=0\r\n",
		Crop: &CropRect{X: -1, Y: 0, W: 64, H: 64},
	})
	var valErr *WebRTCValidationError
	if !errors.As(err, &valErr) {
		t.Fatalf("expected *WebRTCValidationError for bad crop, got %v", err)
	}

	norm, err := normalizeAndValidateOffer(WebRTCOfferRequest{
		Type: "offer",
		SDP:  "v=0\r\n",
		Crop: &CropRect{X: 10, Y: 20, W: 100, H: 80},
	})
	if err != nil {
		t.Fatalf("valid crop offer failed: %v", err)
	}
	if norm.Crop == nil || *norm.Crop != (CropRect{X: 10, Y: 20, W: 100, H: 80}) {
		t.Fatalf("unexpected normalized crop: %+v", norm.Crop)
	}
}

func TestCropJPEGRejectsAbsurdDimensions(t *testing.T) {
	t.Parallel()
	// Minimal JPEG header declaring SOF0 10000x10000 (exceeds maxDecodeDimension=8192 and 36MP).
	crafted := []byte{
		0xFF, 0xD8, // SOI
		0xFF, 0xC0, // SOF0
		0x00, 0x0B, // length 11
		0x08,       // precision
		0x27, 0x10, // height = 10000
		0x27, 0x10, // width = 10000
		0x01, // components
		0x01, 0x11, 0x00,
		0xFF, 0xD9, // EOI
	}
	if _, err := CropJPEG(crafted, CropRect{X: 0, Y: 0, W: 64, H: 64}, 80); err == nil {
		t.Fatal("expected oversized JPEG header to be rejected before decode")
	}
}
