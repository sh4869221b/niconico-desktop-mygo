package main

import (
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Each window retains one adjusted theme. MyGo reuses the input address
// across frames, so compare the snapshot by value and keep published themes
// immutable for UI elements that still refer to them.
type appThemeCache struct {
	input  ui.Theme
	output *ui.Theme
}

func (c *appThemeCache) theme(original *ui.Theme) *ui.Theme {
	if c.output != nil && c.input == *original {
		return c.output
	}
	var output *ui.Theme
	if c.output != nil && appContrastInputs(&c.input) == appContrastInputs(original) {
		next := *original
		next.Accent, next.AccentHover, next.AccentPressed = c.output.Accent, c.output.AccentHover, c.output.AccentPressed
		next.AccentText, next.TextMuted = c.output.AccentText, c.output.TextMuted
		output = &next
	} else {
		output = readableAppTheme(original)
	}
	c.input, c.output = *original, output
	return output
}

func appContrastInputs(t *ui.Theme) [9]style.Color {
	return [9]style.Color{t.Accent, t.AccentHover, t.AccentPressed, t.Text, t.TextMuted,
		t.Background, t.Surface, t.SurfaceHover, t.SurfacePressed}
}

// Apply after the system's accent and high-contrast preferences. One text
// color must work on all three faces of the same primary button.
func readableAppTheme(original *ui.Theme) *ui.Theme {
	t := *original
	black, white := style.RGB(0, 0, 0), style.RGB(255, 255, 255)
	faces := []style.Color{t.Accent, t.AccentHover, t.AccentPressed}
	worst := func(fg style.Color) float64 {
		ratio := 21.0
		for _, bg := range faces {
			ratio = min(ratio, colorContrast(fg, bg))
		}
		return ratio
	}
	fg := white
	if worst(black) > worst(white) {
		fg = black
	}
	t.AccentText = fg
	far := black
	if fg == black {
		far = white
	}
	fit := func(bg style.Color) style.Color {
		for step := 0; step <= 100; step++ {
			candidate := bg.Mix(far, float32(step)/100)
			if colorContrast(fg, candidate) >= 4.5 {
				return candidate
			}
		}
		return far
	}
	t.Accent, t.AccentHover, t.AccentPressed = fit(t.Accent), fit(t.AccentHover), fit(t.AccentPressed)
	for step := 0; step <= 100; step++ {
		candidate := original.TextMuted.Mix(t.Text, float32(step)/100)
		valid := true
		for _, bg := range []style.Color{t.Background, t.Surface, t.SurfaceHover, t.SurfacePressed} {
			valid = valid && colorContrast(candidate, bg) >= 4.5
		}
		if valid {
			t.TextMuted = candidate
			break
		}
	}
	return &t
}

func colorContrast(a, b style.Color) float64 {
	lum := func(c style.Color) float64 {
		linear := func(v uint8) float64 {
			s := float64(v) / 255
			if s <= 0.04045 {
				return s / 12.92
			}
			return math.Pow((s+0.055)/1.055, 2.4)
		}
		return 0.2126*linear(c.R) + 0.7152*linear(c.G) + 0.0722*linear(c.B)
	}
	x, y := lum(a), lum(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}
