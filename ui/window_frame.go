package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"github.com/paradoxe35/encre/internal/overlay"
)

const (
	windowRadius = 12
	sheetRadius  = 10
)

// windowFrame is the settings window's solid surface, rounded when the window draws its own title bar.
type windowFrame struct {
	window    fyne.Window
	frameless bool
}

func newWindowFrame(window fyne.Window, frameless bool) *windowFrame {
	return &windowFrame{window: window, frameless: frameless}
}

// dress lays the window's surface under body and puts body on a sheet below the title bar.
func (f *windowFrame) dress(bar, body fyne.CanvasObject) fyne.CanvasObject {
	layers := []fyne.CanvasObject{newThemedFill(colorNameChrome, "", 0)}
	if f.frameless {
		layers = append(layers, newThemedFill("", colorNameChromeEdge, f.corner()))
	}
	pad := theme.Padding()
	top := pad
	if bar != nil {
		top = 0
	}
	sheeted := container.New(layout.NewCustomPaddedLayout(top, pad, pad, pad),
		container.NewStack(newThemedFill(colorNameSheet, colorNameSheetEdge, sheetRadius), body))
	return container.NewStack(append(layers, container.NewBorder(bar, nil, nil, nil, sheeted))...)
}

// corner is the radius the window is cut to, which only a frameless one is.
func (f *windowFrame) corner() float32 {
	if !f.frameless {
		return 0
	}
	return overlay.Corner(windowRadius)
}

func (f *windowFrame) show(show func()) {
	show()
	if f == nil || !f.frameless {
		return
	}
	look := overlay.Look{Radius: int(windowRadius * f.window.Canvas().Scale())}
	onNative(f.window, func(handle uintptr) { overlay.Shape(handle, look) })
}
