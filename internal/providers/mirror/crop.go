package mirror

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"strconv"
	"strings"
)

const (
	// MinCropDimension is the minimum allowed width or height for a screen crop rect.
	MinCropDimension = 16
	// MaxCropWidth is the maximum allowed crop width.
	MaxCropWidth = 3840
	// MaxCropHeight is the maximum allowed crop height.
	MaxCropHeight = 2160
	// maxDecodeDimension and maxDecodePixels guard jpeg.Decode against decompression bombs.
	maxDecodeDimension = 8192
	maxDecodePixels    = 36_000_000
)

// CropRect defines a sub-rectangle in source frame coordinates.
type CropRect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// Validate checks that the crop origin is non-negative and dimensions are within [16..3840] x [16..2160].
func (r CropRect) Validate() error {
	if r.X < 0 || r.Y < 0 {
		return fmt.Errorf("crop origin (%d,%d) must be non-negative", r.X, r.Y)
	}
	if r.W < MinCropDimension || r.W > MaxCropWidth {
		return fmt.Errorf("crop width %d out of range [%d..%d]", r.W, MinCropDimension, MaxCropWidth)
	}
	if r.H < MinCropDimension || r.H > MaxCropHeight {
		return fmt.Errorf("crop height %d out of range [%d..%d]", r.H, MinCropDimension, MaxCropHeight)
	}
	return nil
}

// ParseCropParam parses an optional "x,y,w,h" query parameter.
// An empty string returns a zero CropRect and nil error.
func ParseCropParam(raw string) (CropRect, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return CropRect{}, nil
	}
	parts := strings.Split(trimmed, ",")
	if len(parts) != 4 {
		return CropRect{}, errors.New("crop must have exactly 4 comma-separated integers: x,y,w,h")
	}
	vals := make([]int, 4)
	for i, p := range parts {
		v, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return CropRect{}, fmt.Errorf("invalid crop component %q: %w", p, err)
		}
		vals[i] = v
	}
	rect := CropRect{X: vals[0], Y: vals[1], W: vals[2], H: vals[3]}
	if err := rect.Validate(); err != nil {
		return CropRect{}, err
	}
	return rect, nil
}

// CropJPEG decodes a JPEG frame, validates rect against frame bounds, crops via SubImage (with fallback copy),
// and re-encodes as JPEG at the requested quality.
func CropJPEG(jpegBytes []byte, rect CropRect, quality int) ([]byte, error) {
	if err := rect.Validate(); err != nil {
		return nil, err
	}
	if len(jpegBytes) == 0 {
		return nil, errors.New("empty jpeg payload")
	}
	if quality <= 0 {
		quality = 75
	} else if quality > 100 {
		quality = 100
	}

	cfg, err := jpeg.DecodeConfig(bytes.NewReader(jpegBytes))
	if err != nil {
		return nil, fmt.Errorf("decode jpeg config: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxDecodeDimension || cfg.Height > maxDecodeDimension || int64(cfg.Width)*int64(cfg.Height) > maxDecodePixels {
		return nil, fmt.Errorf("jpeg dimensions %dx%d exceed safe decode limits", cfg.Width, cfg.Height)
	}

	img, err := jpeg.Decode(bytes.NewReader(jpegBytes))
	if err != nil {
		return nil, fmt.Errorf("decode jpeg: %w", err)
	}
	bounds := img.Bounds()
	if rect.X >= bounds.Dx() || rect.Y >= bounds.Dy() {
		return nil, fmt.Errorf("crop origin (%d,%d) outside frame bounds %dx%d", rect.X, rect.Y, bounds.Dx(), bounds.Dy())
	}

	target := image.Rect(
		bounds.Min.X+rect.X,
		bounds.Min.Y+rect.Y,
		bounds.Min.X+rect.X+rect.W,
		bounds.Min.Y+rect.Y+rect.H,
	)
	sub := bounds.Intersect(target)
	if sub.Empty() {
		return nil, errors.New("crop rectangle does not intersect frame")
	}

	var cropped image.Image
	type subImager interface {
		SubImage(r image.Rectangle) image.Image
	}
	if si, ok := img.(subImager); ok {
		cropped = si.SubImage(sub)
	} else {
		dst := image.NewRGBA(image.Rect(0, 0, sub.Dx(), sub.Dy()))
		draw.Draw(dst, dst.Bounds(), img, sub.Min, draw.Src)
		cropped = dst
	}

	var out bytes.Buffer
	if err := jpeg.Encode(&out, cropped, &jpeg.Options{Quality: quality}); err != nil {
		return nil, fmt.Errorf("encode cropped jpeg: %w", err)
	}
	return out.Bytes(), nil
}
