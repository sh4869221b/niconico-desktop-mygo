package main

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestAppColorsHaveReadableNormalHoverAndPressedText(t *testing.T) {
	for _, base := range []*ui.Theme{ui.LightTheme(), ui.DarkTheme()} {
		for _, accent := range []s.Color{{}, s.Hex("#ffff00"), s.Hex("#0078d4"), s.Hex("#ff0000"), s.Hex("#000000"), s.Hex("#ffffff")} {
			for _, high := range []bool{false, true} {
				theme := readableAppTheme(base.WithPreferences(ui.Preferences{Accent: accent, HighContrast: high}))
				for _, bg := range []s.Color{theme.Accent, theme.AccentHover, theme.AccentPressed} {
					if got := colorContrast(theme.AccentText, bg); got < 4.5 {
						t.Fatalf("dark=%t accent=%v high=%t primary contrast %f", base.Dark, accent, high, got)
					}
				}
				for _, bg := range []s.Color{theme.Background, theme.Surface, theme.SurfaceHover, theme.SurfacePressed} {
					if got := colorContrast(theme.TextMuted, bg); got < 4.5 {
						t.Fatalf("secondary contrast %f", got)
					}
				}
			}
		}
	}
}

func TestOriginalColorsReproduceReportedContrast(t *testing.T) {
	dark := ui.DarkTheme()
	if got := colorContrast(dark.AccentText, dark.Accent); got < 3.6 || got > 3.8 {
		t.Fatalf("unexpected baseline %f", got)
	}
	if got := colorContrast(dark.AccentText, dark.AccentHover); got < 2.5 || got > 2.6 {
		t.Fatalf("unexpected hover baseline %f", got)
	}
}

func TestAppThemeCacheComparesValuesAndKeepsPublishedThemes(t *testing.T) {
	var cache appThemeCache
	input := ui.LightTheme()
	first := cache.theme(input)
	if got := cache.theme(input); got != first {
		t.Fatal("identical theme did not reuse the adjusted output")
	}
	input.Font, input.FontSize = "fixture font", 24
	fontChanged := cache.theme(input)
	if fontChanged == first || fontChanged.Font != input.Font || fontChanged.FontSize != 24 ||
		fontChanged.AccentText != first.AccentText || first.Font == input.Font {
		t.Fatal("font-only change did not preserve fresh and previously published themes")
	}
	*input = *ui.DarkTheme().WithPreferences(ui.Preferences{Accent: s.Hex("#ffff00"), HighContrast: true})
	if got, want := cache.theme(input), readableAppTheme(input); *got != *want || got == fontChanged {
		t.Fatal("same-address appearance change used a stale output")
	}
}

func TestBrowserAndPlayerThemesFollowTheirOwnPreferences(t *testing.T) {
	b := &browser{closed: true, navigation: []screenRoute{routeFor(home)}}
	p := &playerWindow{native: &nativePlayer{hideCommentPanel: true}}
	main := ui.NewTester(b.draw, 1000, 700)
	var reducedMotion bool
	player := ui.NewTester(func() {
		c := ui.Current()
		b.drawPlayer(p)
		ui.Watch(func() bool { return c.Preferences().ReduceMotion }, func(value, _ bool) { reducedMotion = value })
	}, 1000, 700)
	main.SetPreferences(ui.Preferences{Accent: s.Hex("#0078d4")})
	player.SetDark(true)
	player.SetPreferences(ui.Preferences{Accent: s.Hex("#ffff00"), HighContrast: true, TextScale: 1.5, ReduceMotion: true})
	mainTheme, playerTheme := b.themeCache.output, p.themeCache.output
	if mainTheme == nil || playerTheme == nil || mainTheme.Dark || !playerTheme.Dark ||
		playerTheme.FontSize <= mainTheme.FontSize || !reducedMotion || mainTheme.Accent == playerTheme.Accent {
		t.Fatal("distinct window preferences were not reflected in the app draws")
	}
	main.Frame()
	player.Frame()
	if b.themeCache.output != mainTheme || p.themeCache.output != playerTheme {
		t.Fatal("unchanged windows did not retain independent outputs")
	}
	player.SetPreferences(ui.Preferences{Accent: s.Hex("#ffff00"), HighContrast: true, TextScale: 1.5})
	if reducedMotion || appContrastInputs(p.themeCache.output) != appContrastInputs(playerTheme) {
		t.Fatal("motion-only change did not retain the adjusted colors")
	}
}

var adjustedThemeBench *ui.Theme

func BenchmarkAppContrast(b *testing.B) {
	for _, tc := range []struct {
		name  string
		input *ui.Theme
	}{{"light", ui.LightTheme()}, {"dark", ui.DarkTheme()}} {
		b.Run(tc.name+"/full", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				adjustedThemeBench = readableAppTheme(tc.input)
			}
		})
		b.Run(tc.name+"/cached", func(b *testing.B) {
			var cache appThemeCache
			cache.theme(tc.input)
			b.ReportAllocs()
			for b.Loop() {
				adjustedThemeBench = cache.theme(tc.input)
			}
		})
	}
}
