package ui

import (
	"image/color"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
)

type titleBarCalls struct{ drag, minimize, close int }

func titleBarFor(t *testing.T) (*titleBar, *titleBarCalls, fyne.Window) {
	t.Helper()
	a := withDefaultTheme(t)
	calls := &titleBarCalls{}
	bar := newTitleBar(theme.FyneLogo(), "Encre",
		func() { calls.drag++ }, func() { calls.minimize++ }, func() { calls.close++ })
	w := a.NewWindow("")
	t.Cleanup(w.Close)
	w.SetContent(bar)
	w.Resize(fyne.NewSize(windowWidth, titleBarHeight))
	return bar, calls, w
}

func chromeButtons(t *testing.T, w fyne.Window) []*chromeButton {
	t.Helper()
	var buttons []*chromeButton
	for _, object := range test.LaidOutObjects(w.Content()) {
		if button, ok := object.(*chromeButton); ok {
			buttons = append(buttons, button)
		}
	}
	if len(buttons) != 2 {
		t.Fatalf("found %d title bar buttons, want minimize and close", len(buttons))
	}
	return buttons
}

func TestTitleBarButtonsMinimizeAndClose(t *testing.T) {
	_, calls, w := titleBarFor(t)
	buttons := chromeButtons(t, w)

	test.Tap(buttons[0])
	if *calls != (titleBarCalls{minimize: 1}) {
		t.Fatalf("after the first button: %+v, want one minimize", *calls)
	}
	test.Tap(buttons[1])
	if *calls != (titleBarCalls{minimize: 1, close: 1}) {
		t.Errorf("after the second button: %+v, want one close too", *calls)
	}
}

func TestOnlyThePrimaryButtonDragsTheWindow(t *testing.T) {
	bar, calls, _ := titleBarFor(t)

	bar.MouseDown(&desktop.MouseEvent{Button: desktop.MouseButtonSecondary})
	if calls.drag != 0 {
		t.Fatalf("a right press dragged the window")
	}
	bar.MouseDown(&desktop.MouseEvent{Button: desktop.MouseButtonPrimary})
	bar.MouseUp(&desktop.MouseEvent{Button: desktop.MouseButtonPrimary})
	if *calls != (titleBarCalls{drag: 1}) {
		t.Errorf("a left press gave %+v, want one drag and nothing else", *calls)
	}
}

func TestTitleBarKeepsItsHeightWithAnEmptyOrLongTitle(t *testing.T) {
	for _, title := range []string{"", "Encre settings with a title far too long to fit beside the window buttons at all"} {
		a := withDefaultTheme(t)
		bar := newTitleBar(theme.FyneLogo(), title, nil, nil, nil)
		w := a.NewWindow("")
		w.SetContent(bar)
		if height := bar.MinSize().Height; height != titleBarHeight {
			t.Errorf("title %q: bar is %v high, want %v", title, height, titleBarHeight)
		}
		if width := bar.MinSize().Width; width > windowWidth {
			t.Errorf("title %q: bar needs %v wide, more than the window's %v", title, width, windowWidth)
		}
		w.Close()
	}
}

func TestTheCloseButtonsHoverKeepsItsIconReadable(t *testing.T) {
	for _, variant := range []fyne.ThemeVariant{theme.VariantLight, theme.VariantDark} {
		icon := color.NRGBAModel.Convert(theme.DefaultTheme().Color(theme.ColorNameForegroundOnPrimary, variant)).(color.NRGBA)
		if ratio := contrast(icon, closeHover); ratio < 4.5 {
			t.Errorf("variant %d: the close icon is %.2f:1 on its hover red, want 4.5:1", variant, ratio)
		}
	}
}

func closingWindow(t *testing.T) (*MainWindow, *int) {
	t.Helper()
	a := withDefaultTheme(t)
	w := &MainWindow{Window: a.NewWindow("Encre"), app: a}
	t.Cleanup(w.Close)
	closed := 0
	w.SetCloseIntercept(func() { closed++ })
	return w, &closed
}

func TestTheCloseButtonDoesWhatClosingDoes(t *testing.T) {
	w, closed := closingWindow(t)
	w.requestClose()
	if *closed != 1 {
		t.Errorf("the close intercept ran %d times, want 1", *closed)
	}
}

func TestTheCloseShortcutDoesWhatClosingDoes(t *testing.T) {
	w, closed := closingWindow(t)
	shortcuts := &fyne.ShortcutHandler{}
	w.addCloseShortcut(shortcuts)
	shortcuts.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyW, Modifier: fyne.KeyModifierShortcutDefault})
	if *closed != 1 {
		t.Errorf("the close intercept ran %d times, want 1", *closed)
	}
}

func TestClosingWithoutAnInterceptHidesTheWindow(t *testing.T) {
	a := withDefaultTheme(t)
	w := &MainWindow{Window: a.NewWindow("Encre"), app: a}
	t.Cleanup(w.Close)
	hidden := 0
	w.SetShowHideCallbacks(nil, func() { hidden++ })
	w.requestClose()
	if hidden != 1 {
		t.Errorf("the window hid %d times, want 1", hidden)
	}
}
