package ui

import (
	"image/color"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// Nothing behind the settings window may show through it.
func TestTheSettingsWindowIsSolid(t *testing.T) {
	test.NewTempApp(t)
	app := newAppTheme(nil)
	for _, variant := range []fyne.ThemeVariant{theme.VariantLight, theme.VariantDark} {
		for _, name := range []fyne.ThemeColorName{colorNameChrome, colorNameSheet} {
			if _, _, _, a := app.Color(name, variant).RGBA(); a != 0xffff {
				t.Errorf("variant %d: %s is see-through (alpha %d)", variant, name, a>>8)
			}
		}
	}
}

func TestSettingsTextStaysReadable(t *testing.T) {
	test.NewTempApp(t)
	app := newAppTheme(nil)
	for _, variant := range []fyne.ThemeVariant{theme.VariantLight, theme.VariantDark} {
		text := color.NRGBAModel.Convert(app.Color(theme.ColorNameForeground, variant)).(color.NRGBA)
		frame := over(app.Color(colorNameChrome, variant), color.Black)
		for where, ground := range map[string]color.NRGBA{"frame": frame, "sheet": over(app.Color(colorNameSheet, variant), frame)} {
			if ratio := contrast(text, ground); ratio < 4.5 {
				t.Errorf("variant %d, %s: text is %.2f:1, want 4.5:1", variant, where, ratio)
			}
		}
	}
}

func TestOnlyAFramelessWindowIsRounded(t *testing.T) {
	a := test.NewTempApp(t)
	a.Settings().SetTheme(newAppTheme(nil))
	w := a.NewWindow("")
	t.Cleanup(w.Close)
	if corner := newWindowFrame(w, false).corner(); corner != 0 {
		t.Errorf("a framed window is cut to a %v corner", corner)
	}
	framed := newWindowFrame(w, true)
	w.SetContent(framed.dress(newTitleBar(theme.FyneLogo(), "Encre", nil, nil, nil), widget.NewLabel("")))
	// Showing hands over to the window even where nothing native is there to shape.
	shown := 0
	framed.show(func() { shown++ })
	if shown != 1 {
		t.Errorf("shown %d times, want 1", shown)
	}
}

func TestAWindowWithoutAFrameStillShows(t *testing.T) {
	var f *windowFrame
	shown := 0
	f.show(func() { shown++ })
	if shown != 1 {
		t.Errorf("shown %d times, want 1", shown)
	}
}
