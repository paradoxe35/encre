//go:build linux || darwin || windows

package overlay

import (
	"errors"
	"fmt"
	"image"
	"sync"
	"unsafe"

	"github.com/go-gl/gl/v2.1/gl"
	"github.com/go-gl/glfw/v3.4/glfw"
	"github.com/paradoxe35/encre/internal/logger"
)

// Distance from the bottom edge of the work area.
const bottomMargin = 48

// Wayland offers no way to place a window or keep it on top without a rarely supported protocol.
func Supported() bool {
	return glfw.GetPlatform() != glfw.PlatformWayland
}

// NativeWayland reports that windows are Wayland's own, not XWayland's, where GLFW gives a key's
// evdev code as its scancode rather than the X11 keycode, eight more.
func NativeWayland() bool {
	return glfw.GetPlatform() == glfw.PlatformWayland
}

// The GL function table is process-wide and shared with Fyne's painter.
var initGL sync.Once

// Rides on Fyne's GLFW: made on Fyne's main thread, unfocused, on top, letting clicks through.
type glfwSurface struct {
	window *glfw.Window
	width  int
	height int
}

func openSurface() (surface, error) {
	if !Supported() {
		return nil, errors.New("floating windows are not available on Wayland")
	}

	screens := attachedScreens()
	if len(screens) == 0 {
		return nil, errors.New("no monitor")
	}

	setHints()
	defer resetHints()

	window, err := glfw.CreateWindow(Width, Height, "Encre", nil, nil)
	if err != nil {
		return nil, fmt.Errorf("could not create the indicator window: %w", err)
	}
	if window == nil {
		return nil, errors.New("the window system refused the indicator window")
	}
	if window.GetAttrib(glfw.TransparentFramebuffer) == glfw.False {
		logger.Warn("Indicator window cannot be transparent here; is a compositor running?")
	}

	// GLFW's hints stop it asking for focus; the window system must be told separately.
	noFocus(window)

	focus, known := focusPoint()
	area := workareaFor(screens, focus, known)
	ww, wh := window.GetSize()
	origin := pillOrigin(area, ww, wh)
	window.SetPos(origin.X, origin.Y)
	// Scaled to the monitor it lands on, the window may have grown or shrunk; centre it again at that size.
	if w, h := window.GetSize(); w != ww || h != wh {
		origin = pillOrigin(area, w, h)
		window.SetPos(origin.X, origin.Y)
	}

	window.MakeContextCurrent()
	var glErr error
	initGL.Do(func() { glErr = gl.Init() })
	if glErr != nil {
		window.Destroy()
		return nil, fmt.Errorf("could not initialize OpenGL for the indicator: %w", glErr)
	}
	// Never let the swap wait for vsync: this runs on Fyne's thread.
	glfw.SwapInterval(0)
	glfw.DetachCurrentContext()

	window.Show()

	fw, fh := window.GetFramebufferSize()
	if fw == 0 || fh == 0 {
		window.Destroy()
		return nil, errors.New("the indicator window has no framebuffer yet")
	}
	return &glfwSurface{window: window, width: fw, height: fh}, nil
}

// Spot is the work area the indicator shows on: that of the screen the user is working on.
type Spot struct {
	workarea image.Rectangle
}

// Workarea is the selected display's usable area in desktop coordinates.
func (s Spot) Workarea() image.Rectangle { return s.workarea }

// FindSpot must run on the UI thread, before one of our windows takes the focus.
func FindSpot() (Spot, bool) {
	if !Supported() {
		return Spot{}, false
	}
	screens := attachedScreens()
	if len(screens) == 0 {
		return Spot{}, false
	}
	focus, known := focusPoint()
	return Spot{workarea: workareaFor(screens, focus, known)}, true
}

// PrimaryDisplayBounds returns the primary display bounds in desktop coordinates.
// On Wayland, where the active display cannot be queried, screenshots use this display.
func PrimaryDisplayBounds() (image.Rectangle, bool) {
	return primaryDisplayBounds(attachedScreens())
}

func primaryDisplayBounds(screens []screen) (image.Rectangle, bool) {
	if len(screens) == 0 {
		return image.Rectangle{}, false
	}
	return screens[0].bounds, true
}

// Frame aligns a window's bottom with the indicator's, so a taller one grows upwards.
func (s Spot) Frame(width, height int) image.Rectangle {
	origin := pillOrigin(s.workarea, width, height)
	return image.Rectangle{Min: origin, Max: origin.Add(image.Pt(width, height))}
}

// attachedScreens lists the monitors in GLFW's virtual coordinates, primary first.
func attachedScreens() []screen {
	var screens []screen
	for _, monitor := range glfw.GetMonitors() {
		mode := monitor.GetVideoMode()
		if mode == nil {
			continue
		}
		x, y := monitor.GetPos()
		wx, wy, ww, wh := monitor.GetWorkarea()
		screens = append(screens, screen{
			bounds:   image.Rect(x, y, x+mode.Width, y+mode.Height),
			workarea: image.Rect(wx, wy, wx+ww, wy+wh),
		})
	}
	return screens
}

func setHints() {
	glfw.WindowHint(glfw.Visible, glfw.False)
	glfw.WindowHint(glfw.Decorated, glfw.False)
	glfw.WindowHint(glfw.Resizable, glfw.False)
	glfw.WindowHint(glfw.Floating, glfw.True)
	glfw.WindowHint(glfw.TransparentFramebuffer, glfw.True)
	glfw.WindowHint(glfw.FocusOnShow, glfw.False)
	glfw.WindowHint(glfw.MousePassthrough, glfw.True)
	glfw.WindowHint(glfw.ScaleToMonitor, glfw.True)
	glfw.WindowHint(glfw.ContextVersionMajor, 2)
	glfw.WindowHint(glfw.ContextVersionMinor, 1)
}

// Fyne does not set these; left behind they would make the settings window float and ignore clicks.
func resetHints() {
	glfw.WindowHint(glfw.Visible, glfw.True)
	glfw.WindowHint(glfw.Decorated, glfw.True)
	glfw.WindowHint(glfw.Resizable, glfw.True)
	glfw.WindowHint(glfw.Floating, glfw.False)
	glfw.WindowHint(glfw.TransparentFramebuffer, glfw.False)
	glfw.WindowHint(glfw.FocusOnShow, glfw.True)
	glfw.WindowHint(glfw.MousePassthrough, glfw.False)
	glfw.WindowHint(glfw.ScaleToMonitor, glfw.False)
}

func (s *glfwSurface) Scale() float64 {
	return float64(s.width) / Width
}

// Present blits the premultiplied frame top-down over a transparent clear.
func (s *glfwSurface) Present(frame *image.RGBA) {
	s.window.MakeContextCurrent()
	defer glfw.DetachCurrentContext()

	gl.Viewport(0, 0, int32(s.width), int32(s.height))
	gl.ClearColor(0, 0, 0, 0)
	gl.Clear(gl.COLOR_BUFFER_BIT)

	gl.PixelStorei(gl.UNPACK_ALIGNMENT, 1)
	gl.RasterPos2i(-1, 1)
	gl.PixelZoom(1, -1)
	b := frame.Bounds()
	gl.DrawPixels(int32(b.Dx()), int32(b.Dy()), gl.RGBA, gl.UNSIGNED_BYTE, unsafe.Pointer(&frame.Pix[0]))

	s.window.SwapBuffers()
}

func (s *glfwSurface) Close() {
	s.window.Destroy()
}

// The alpha framebuffer hint is reset at once: Fyne never resets hints, so it would leak.
func Transparent(create func()) {
	glfw.WindowHint(glfw.TransparentFramebuffer, glfw.True)
	defer glfw.WindowHint(glfw.TransparentFramebuffer, glfw.False)
	create()
}
