package ui

import (
	"image"
	"time"

	"github.com/paradoxe35/encre/internal/logger"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"github.com/paradoxe35/encre/internal/overlay"
)

const (
	windowRadius = 12
	sheetRadius  = 10
	// trackEvery is how often a frosted backdrop checks the window has moved, as nothing reports it.
	trackEvery = 50 * time.Millisecond
)

// windowGlass is the settings window's surface: the desktop behind it where the system allows, under a
// tint that keeps text readable, else a solid frame.
type windowGlass struct {
	window    fyne.Window
	frameless bool
	backdrop  overlay.Backdrop
	// frosted is the screen around the window, blurred, taken while the window was hidden; behind is where.
	frosted *canvas.Image
	behind  image.Rectangle
	origin  image.Point
	created bool
	shown   bool
	stop    chan struct{}
}

func newWindowGlass(window fyne.Window, frameless bool) *windowGlass {
	g := &windowGlass{window: window, frameless: frameless}
	if frameless {
		g.backdrop = overlay.GlassBackdrop()
	}
	return g
}

// dress lays the window's surface under body and puts body on a sheet below the title bar.
func (g *windowGlass) dress(bar, body fyne.CanvasObject) fyne.CanvasObject {
	chrome, radius := colorNameChrome, float32(0)
	sheet := colorNameSheetGlass
	var layers []fyne.CanvasObject
	switch g.backdrop {
	case overlay.BackdropBlurred:
		chrome, radius = colorNameChromeGlass, g.corner()
	case overlay.BackdropSharp:
		chrome, radius = colorNameChromeSharp, g.corner()
	case overlay.BackdropFrosted:
		g.frosted = &canvas.Image{FillMode: canvas.ImageFillStretch, ScaleMode: canvas.ImageScaleSmooth}
		g.frosted.Hide()
		layers = append(layers, newThemedFill(colorNameChrome, "", 0), container.NewWithoutLayout(g.frosted))
		chrome = colorNameChromeGlass
	default:
		sheet = colorNameSheet
	}
	layers = append(layers, newThemedFill(chrome, "", radius))
	if g.frameless {
		layers = append(layers, newThemedFill("", colorNameChromeEdge, g.corner()))
	}

	pad := theme.Padding()
	top := pad
	if bar != nil {
		top = 0
	}
	sheeted := container.New(layout.NewCustomPaddedLayout(top, pad, pad, pad),
		container.NewStack(newThemedFill(sheet, colorNameSheetEdge, sheetRadius), body))
	return container.NewStack(append(layers, container.NewBorder(bar, nil, nil, nil, sheeted))...)
}

func (g *windowGlass) seeThrough() bool {
	return g.backdrop == overlay.BackdropBlurred || g.backdrop == overlay.BackdropSharp
}

// corner is the radius the window is cut to, which only a frameless one is.
func (g *windowGlass) corner() float32 {
	if !g.frameless {
		return 0
	}
	return overlay.Corner(windowRadius)
}

// show frosts the screen before the window covers it; a see-through window must be made so from the start.
func (g *windowGlass) show(show func()) {
	if g == nil {
		show()
		return
	}
	_, native := g.window.(driver.NativeWindow)
	if g.frosted != nil && !g.shown && native {
		logger.Info("showtrace: frost start")
		g.frost()
		logger.Info("showtrace: frost done")
	}
	if !g.created && g.seeThrough() && native {
		overlay.Transparent(show)
	} else {
		show()
	}
	logger.Info("showtrace: shown")
	g.created, g.shown = true, true
	g.shape()
	logger.Info("showtrace: shaped")
	if g.frosted != nil && g.frosted.Visible() {
		g.follow()
	}
}

func (g *windowGlass) hidden() {
	if g == nil {
		return
	}
	g.shown = false
	if g.stop != nil {
		close(g.stop)
		g.stop = nil
	}
}

func (g *windowGlass) shape() {
	if !g.frameless {
		return
	}
	look := overlay.Look{Radius: int(windowRadius * g.window.Canvas().Scale()), Glass: g.seeThrough()}
	onNative(g.window, func(handle uintptr) { overlay.Shape(handle, look) })
}

func (g *windowGlass) frost() {
	g.frosted.Hide()
	origin, _ := g.nativeOrigin()
	area, ok := overlay.ScreenAt(origin)
	if !ok {
		return
	}
	shot, behind, ok := overlay.Frosted(area)
	if !ok {
		return
	}
	g.frosted.Image, g.behind = shot, behind
	g.origin = image.Pt(-1<<30, -1<<30)
	g.frosted.Show()
}

func (g *windowGlass) nativeOrigin() (image.Point, bool) {
	var origin image.Point
	var known bool
	onNative(g.window, func(handle uintptr) { origin, known = overlay.Origin(handle) })
	return origin, known
}

func (g *windowGlass) follow() {
	g.place()
	if g.stop != nil {
		return
	}
	stop := make(chan struct{})
	g.stop = stop
	go func() {
		ticker := time.NewTicker(trackEvery)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				fyne.Do(func() {
					if g.stop == stop {
						g.place()
					}
				})
			}
		}
	}()
}

// place keeps the frosted screen where it was taken as the window moves over it.
func (g *windowGlass) place() {
	origin, ok := g.nativeOrigin()
	if !ok || origin == g.origin {
		return
	}
	g.origin = origin
	scale := g.window.Canvas().Scale()
	g.frosted.Move(fyne.NewPos(float32(g.behind.Min.X-origin.X)/scale, float32(g.behind.Min.Y-origin.Y)/scale))
	g.frosted.Resize(fyne.NewSize(float32(g.behind.Dx())/scale, float32(g.behind.Dy())/scale))
	g.frosted.Refresh()
}
