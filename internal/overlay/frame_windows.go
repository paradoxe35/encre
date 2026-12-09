package overlay

import (
	"image"
	"unsafe"
)

const (
	wmNCLButtonDown = 0x00A1
	wmLButtonUp     = 0x0202
	htCaption       = 2

	swMinimize = 6
	swRestore  = 9
)

var (
	releaseCapture = user32.NewProc("ReleaseCapture")
	sendMessageW   = user32.NewProc("SendMessageW")
	postMessageW   = user32.NewProc("PostMessageW")
	isIconic       = user32.NewProc("IsIconic")
)

// Frameless reports whether a window can go without the native frame and still be moved.
func Frameless() bool { return true }

// BeginDrag runs Windows' own move loop as a press on a caption would; the loop keeps the
// button's release, so GLFW is sent one to know the button is up.
func BeginDrag(window uintptr) {
	if window == 0 {
		return
	}
	var p winPoint
	getCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	releaseCapture.Call()
	sendMessageW.Call(window, wmNCLButtonDown, htCaption, uintptr(uint16(p.x))|uintptr(uint16(p.y))<<16)
	postMessageW.Call(window, wmLButtonUp, 0, 0)
}

func Minimize(window uintptr) {
	if window != 0 {
		showWindow.Call(window, swMinimize)
	}
}

// Restore brings a minimized window back, which showing it alone leaves minimized.
func Restore(window uintptr) {
	if window == 0 {
		return
	}
	if iconic, _, _ := isIconic.Call(window); iconic != 0 {
		showWindow.Call(window, swRestore)
	}
}

// Origin is the window's top-left corner on the screen, in pixels.
func Origin(window uintptr) (image.Point, bool) {
	if window == 0 {
		return image.Point{}, false
	}
	var r winRect
	if ok, _, _ := getWindowRect.Call(window, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return image.Point{}, false
	}
	return image.Pt(int(r.left), int(r.top)), true
}

// Shape rounds an app window's corners on Windows 11; the glass behind it is Encre's own drawing.
func Shape(window uintptr, _ Look) {
	if window == 0 {
		return
	}
	corner := uint32(dwmwcpRound)
	dwmSetWindowAttribute.Call(window, dwmwaWindowCornerPreference, uintptr(unsafe.Pointer(&corner)), unsafe.Sizeof(corner))
}
