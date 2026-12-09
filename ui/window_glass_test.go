package ui

import (
	"image/color"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/paradoxe35/encre/internal/overlay"
)

// Text in the settings window must reach 4.5:1 over its frame and its sheet, whatever desktop shows through.
func TestSettingsTextStaysReadableOnGlass(t *testing.T) {
	test.NewTempApp(t)
	app := newAppTheme(nil)
	desktops := []color.Color{color.Black, color.White, hex(0xe63946), hex(0xf6d365), hex(0x2a9d8f)}
	surfaces := []struct {
		name   string
		chrome fyne.ThemeColorName
		sheet  fyne.ThemeColorName
		// seen composites a see-through window's fill over the desktop.
		seen func(fill, desktop color.Color) color.NRGBA
	}{
		{"solid", colorNameChrome, colorNameSheet, over},
		{"frosted", colorNameChromeGlass, colorNameSheetGlass, over},
		{"blurred", colorNameChromeGlass, colorNameSheetGlass, throughWindow},
		{"sharp", colorNameChromeSharp, colorNameSheetGlass, throughWindow},
	}
	for _, variant := range []fyne.ThemeVariant{theme.VariantLight, theme.VariantDark} {
		text := color.NRGBAModel.Convert(app.Color(theme.ColorNameForeground, variant)).(color.NRGBA)
		for _, surface := range surfaces {
			chrome := app.Color(surface.chrome, variant)
			sheet := app.Color(surface.sheet, variant)
			for _, desktop := range desktops {
				frame := surface.seen(chrome, desktop)
				for where, ground := range map[string]color.NRGBA{"frame": frame, "sheet": over(sheet, frame)} {
					if ratio := contrast(text, ground); ratio < 4.5 {
						t.Errorf("variant %d, %s %s over %v: text is %.2f:1, want 4.5:1", variant, surface.name, where, desktop, ratio)
					}
				}
			}
		}
	}
}

func TestOnlyAFramelessWindowIsGlazedAndRounded(t *testing.T) {
	a := test.NewTempApp(t)
	a.Settings().SetTheme(newAppTheme(nil))
	w := a.NewWindow("")
	t.Cleanup(w.Close)

	framed := newWindowGlass(w, false)
	if framed.backdrop != overlay.BackdropNone || framed.corner() != 0 || framed.seeThrough() {
		t.Errorf("a framed window got glass %v and corner %v", framed.backdrop, framed.corner())
	}
	framed.dress(nil, nil)
	if framed.frosted != nil {
		t.Errorf("a framed window frosts the screen behind it")
	}
}

func TestEveryBackdropDressesTheWindow(t *testing.T) {
	a := test.NewTempApp(t)
	a.Settings().SetTheme(newAppTheme(nil))
	for _, backdrop := range []overlay.Backdrop{overlay.BackdropNone, overlay.BackdropSharp, overlay.BackdropBlurred, overlay.BackdropFrosted} {
		w := a.NewWindow("")
		g := &windowGlass{window: w, frameless: true, backdrop: backdrop}
		w.SetContent(g.dress(newTitleBar(theme.FyneLogo(), "Encre", nil, nil, nil), widget.NewLabel("")))
		if (g.frosted != nil) != (backdrop == overlay.BackdropFrosted) {
			t.Errorf("backdrop %v: frosted layer %v", backdrop, g.frosted != nil)
		}
		if g.seeThrough() != (backdrop == overlay.BackdropBlurred || backdrop == overlay.BackdropSharp) {
			t.Errorf("backdrop %v: see-through is %v", backdrop, g.seeThrough())
		}
		// Showing hands over to the window even where nothing native is there to shape or frost.
		shown := 0
		g.show(func() { shown++ })
		g.hidden()
		if shown != 1 {
			t.Errorf("backdrop %v: shown %d times, want 1", backdrop, shown)
		}
		w.Close()
	}
}

func TestAWindowWithoutGlassStillShows(t *testing.T) {
	var g *windowGlass
	shown := 0
	g.show(func() { shown++ })
	g.hidden()
	if shown != 1 {
		t.Errorf("shown %d times, want 1", shown)
	}
}
