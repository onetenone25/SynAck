package ui

import (
	"image/color"
	"os"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// synackTheme delegates to Fyne's default theme so OS light/dark mode and
// Fyne v2.8+'s native system CJK font fallback (fontscan) work across Windows,
// Linux, and Android without duplicating a 9+ MB TTF buffer in the Go heap.
// On minimal Linux systems without fontconfig/system CJK fallback, users may
// optionally point SYNACK_FONT_PATH at a local .ttf/.otf file.
type synackTheme struct {
	base       fyne.Theme
	customFont fyne.Resource
}

func newSynackTheme() fyne.Theme {
	if customPath := os.Getenv("SYNACK_FONT_PATH"); customPath != "" {
		if data, err := os.ReadFile(customPath); err == nil && len(data) > 0 {
			return &synackTheme{
				base:       theme.DefaultTheme(),
				customFont: fyne.NewStaticResource("custom-font.ttf", data),
			}
		}
	}
	return theme.DefaultTheme()
}

func (t *synackTheme) Color(n fyne.ThemeColorName, v fyne.ThemeVariant) color.Color {
	return t.base.Color(n, v)
}

func (t *synackTheme) Font(s fyne.TextStyle) fyne.Resource {
	if t.customFont != nil && !s.Monospace {
		return t.customFont
	}
	return t.base.Font(s)
}

func (t *synackTheme) Icon(n fyne.ThemeIconName) fyne.Resource {
	return t.base.Icon(n)
}

func (t *synackTheme) Size(n fyne.ThemeSizeName) float32 {
	return t.base.Size(n)
}
