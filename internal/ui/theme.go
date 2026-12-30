package ui

import (
	"image/color"
	"os"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// synackTheme delegates colors/sizes/icons to Fyne's default theme (automatically
// following OS light/dark mode per Section 10) while loading a local system CJK
// TrueType font when available so Chinese characters render crisply with zero binary bloat.
type synackTheme struct {
	base    fyne.Theme
	cjkFont fyne.Resource
}

func newSynackTheme() fyne.Theme {
	candidates := []string{
		`C:\Windows\Fonts\simhei.ttf`,
		`C:\Windows\Fonts\msyh.ttf`,
		`C:\Windows\Fonts\Deng.ttf`,
		`/usr/share/fonts/truetype/noto/NotoSansCJK-Regular.ttf`,
		`/usr/share/fonts/truetype/wqy/wqy-microhei.ttc`,
		`/system/fonts/NotoSansCJK-Regular.ttc`,
	}
	var res fyne.Resource
	for _, p := range candidates {
		if data, err := os.ReadFile(p); err == nil && len(data) > 0 {
			res = fyne.NewStaticResource("cjk-font.ttf", data)
			break
		}
	}
	return &synackTheme{
		base:    theme.DefaultTheme(),
		cjkFont: res,
	}
}

func (t *synackTheme) Color(n fyne.ThemeColorName, v fyne.ThemeVariant) color.Color {
	return t.base.Color(n, v)
}

func (t *synackTheme) Font(s fyne.TextStyle) fyne.Resource {
	if t.cjkFont != nil && !s.Monospace {
		return t.cjkFont
	}
	return t.base.Font(s)
}

func (t *synackTheme) Icon(n fyne.ThemeIconName) fyne.Resource {
	return t.base.Icon(n)
}

func (t *synackTheme) Size(n fyne.ThemeSizeName) float32 {
	return t.base.Size(n)
}
