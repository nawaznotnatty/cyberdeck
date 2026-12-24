package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	// ThemePackSchemaVersion is the current supported .cyberdeck-theme.json schema version.
	ThemePackSchemaVersion = 1
	// MaxThemePackBytes caps .cyberdeck-theme.json payloads at 32 KiB.
	MaxThemePackBytes = 32 * 1024
)

var (
	themeSlugPattern = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)
	hexColorPattern  = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
)

// ThemePack defines an exportable/importable .cyberdeck-theme.json accent and geometry pack.
type ThemePack struct {
	SchemaVersion     int     `json:"schemaVersion"`
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	BaseTheme         string  `json:"baseTheme"`         // dark | light | braun | field | eink
	AccentPreset      string  `json:"accentPreset"`      // signal_red | braun_orange | amber_crt | phosphor_green | pure_mono | custom
	AccentHex         string  `json:"accentHex"`         // #RRGGBB
	DotDensity        string  `json:"dotDensity"`        // sparse | normal | dense
	CornerRadiusScale float64 `json:"cornerRadiusScale"` // [0.0..1.5]
	FontScale         float64 `json:"fontScale"`         // [0.85..1.25]
}

// DefaultThemePack returns the built-in Signal Red dark industrial theme pack.
func DefaultThemePack() ThemePack {
	return ThemePack{
		SchemaVersion:     ThemePackSchemaVersion,
		ID:                "signal-red-default",
		Name:              "Signal Red",
		BaseTheme:         "dark",
		AccentPreset:      "signal_red",
		AccentHex:         "#D71921",
		DotDensity:        "normal",
		CornerRadiusScale: 1.0,
		FontScale:         1.0,
	}
}

// AccentPresetHex resolves a named accent preset to its canonical #RRGGBB hex value.
func AccentPresetHex(preset string) (string, bool) {
	switch preset {
	case "signal_red":
		return "#D71921", true
	case "braun_orange":
		return "#FF5500", true
	case "amber_crt":
		return "#FFB000", true
	case "phosphor_green":
		return "#33FF66", true
	case "pure_mono":
		return "#F4F4F4", true
	default:
		return "", false
	}
}

// ParseThemePack validates size limits, decodes JSON, and enforces ThemePack invariants.
func ParseThemePack(raw []byte) (ThemePack, error) {
	if len(raw) == 0 {
		return ThemePack{}, errors.New("theme pack payload is empty")
	}
	if len(raw) > MaxThemePackBytes {
		return ThemePack{}, fmt.Errorf("theme pack size %d bytes exceeds max %d bytes", len(raw), MaxThemePackBytes)
	}
	var pack ThemePack
	if err := json.Unmarshal(raw, &pack); err != nil {
		return ThemePack{}, fmt.Errorf("decode theme pack: %w", err)
	}
	if err := pack.Validate(); err != nil {
		return ThemePack{}, err
	}
	return pack, nil
}

// Validate verifies all ThemePack fields and numeric ranges.
func (t ThemePack) Validate() error {
	if t.SchemaVersion != ThemePackSchemaVersion {
		return fmt.Errorf("themePack schemaVersion %d must equal %d", t.SchemaVersion, ThemePackSchemaVersion)
	}
	if !themeSlugPattern.MatchString(t.ID) {
		return fmt.Errorf("themePack id %q must match ^[a-z0-9-]{1,64}$", t.ID)
	}
	trimmedName := strings.TrimSpace(t.Name)
	if trimmedName == "" || utf8.RuneCountInString(t.Name) > 64 {
		return errors.New("themePack name must be 1..64 characters")
	}
	switch t.BaseTheme {
	case "dark", "light", "braun", "field", "eink":
	default:
		return fmt.Errorf("themePack baseTheme %q invalid", t.BaseTheme)
	}
	switch t.AccentPreset {
	case "signal_red", "braun_orange", "amber_crt", "phosphor_green", "pure_mono", "custom":
	default:
		return fmt.Errorf("themePack accentPreset %q invalid", t.AccentPreset)
	}
	if !hexColorPattern.MatchString(t.AccentHex) {
		return fmt.Errorf("themePack accentHex %q must match ^#[0-9A-Fa-f]{6}$", t.AccentHex)
	}
	switch t.DotDensity {
	case "sparse", "normal", "dense":
	default:
		return fmt.Errorf("themePack dotDensity %q invalid", t.DotDensity)
	}
	if math.IsNaN(t.CornerRadiusScale) || math.IsInf(t.CornerRadiusScale, 0) || t.CornerRadiusScale < 0.0 || t.CornerRadiusScale > 1.5 {
		return fmt.Errorf("themePack cornerRadiusScale %v out of range [0.0..1.5]", t.CornerRadiusScale)
	}
	if math.IsNaN(t.FontScale) || math.IsInf(t.FontScale, 0) || t.FontScale < 0.85 || t.FontScale > 1.25 {
		return fmt.Errorf("themePack fontScale %v out of range [0.85..1.25]", t.FontScale)
	}
	return nil
}
