//go:build linux && !wayland

package overlay

/*
#cgo LDFLAGS: -lX11
#include <X11/Xlib.h>
#include <X11/Xatom.h>

static int encre_frame_ignore_error(Display* display, XErrorEvent* error) {
    return 0;
}

static int encre_frame_supports(Display* display, const char* name) {
    Atom supported = XInternAtom(display, "_NET_SUPPORTED", True);
    Atom wanted = XInternAtom(display, name, True);
    if (supported == None || wanted == None) {
        return 0;
    }
    Atom type;
    int format;
    unsigned long count, rest;
    unsigned char* data = NULL;
    int found = 0;
    if (XGetWindowProperty(display, DefaultRootWindow(display), supported, 0, 4096, False, XA_ATOM,
                           &type, &format, &count, &rest, &data) == Success && data != NULL) {
        Atom* atoms = (Atom*)data;
        for (unsigned long i = 0; i < count; i++) {
            found |= atoms[i] == wanted;
        }
        XFree(data);
    }
    return found;
}

// The window manager takes over the pointer, so the release it swallows is sent to GLFW in its place.
static void encre_frame_drag(Display* display, Window window) {
    if (!encre_frame_supports(display, "_NET_WM_MOVERESIZE")) {
        return;
    }
    Window root, child;
    int rx, ry, wx, wy;
    unsigned int mask;
    if (!XQueryPointer(display, window, &root, &child, &rx, &ry, &wx, &wy, &mask)) {
        return;
    }
    XUngrabPointer(display, CurrentTime);

    XEvent move = {0};
    move.xclient.type = ClientMessage;
    move.xclient.window = window;
    move.xclient.message_type = XInternAtom(display, "_NET_WM_MOVERESIZE", False);
    move.xclient.format = 32;
    move.xclient.data.l[0] = rx;
    move.xclient.data.l[1] = ry;
    move.xclient.data.l[2] = 8; // _NET_WM_MOVERESIZE_MOVE
    move.xclient.data.l[3] = Button1;
    move.xclient.data.l[4] = 1;
    XSendEvent(display, root, False, SubstructureRedirectMask | SubstructureNotifyMask, &move);

    XEvent release = {0};
    release.xbutton.type = ButtonRelease;
    release.xbutton.display = display;
    release.xbutton.window = window;
    release.xbutton.root = root;
    release.xbutton.time = CurrentTime;
    release.xbutton.x = wx;
    release.xbutton.y = wy;
    release.xbutton.x_root = rx;
    release.xbutton.y_root = ry;
    release.xbutton.state = mask;
    release.xbutton.button = Button1;
    release.xbutton.same_screen = True;
    XSendEvent(display, window, False, ButtonReleaseMask, &release);
    XFlush(display);
}

static void encre_frame_minimize(Display* display, Window window) {
    XIconifyWindow(display, window, DefaultScreen(display));
    XFlush(display);
}

static int encre_frame_origin(Display* display, Window window, int* x, int* y) {
    XSync(display, False);
    XErrorHandler previous = XSetErrorHandler(encre_frame_ignore_error);
    Window child;
    int found = XTranslateCoordinates(display, window, DefaultRootWindow(display), 0, 0, x, y, &child);
    XSync(display, False);
    XSetErrorHandler(previous);
    return found;
}
*/
import "C"

import (
	"image"
	"unsafe"

	"github.com/go-gl/glfw/v3.4/glfw"
)

// Frameless reports whether a window can go without the native frame and still be moved; native Wayland cannot.
func Frameless() bool {
	return glfw.GetPlatform() == glfw.PlatformX11
}

func x11Display() *C.Display {
	return (*C.Display)(unsafe.Pointer(glfw.GetX11Display()))
}

// BeginDrag hands a press on a custom title bar to the window manager, which moves the window.
func BeginDrag(window uintptr) {
	if window == 0 || !Frameless() {
		return
	}
	C.encre_frame_drag(x11Display(), C.Window(window))
}

func Minimize(window uintptr) {
	if window == 0 || !Frameless() {
		return
	}
	C.encre_frame_minimize(x11Display(), C.Window(window))
}

// Restore is a no-op: mapping a minimized window, as showing it does, restores it.
func Restore(uintptr) {}

// Origin is the window's top-left corner on the screen, in pixels.
func Origin(window uintptr) (image.Point, bool) {
	if window == 0 || !Frameless() {
		return image.Point{}, false
	}
	var x, y C.int
	if C.encre_frame_origin(x11Display(), C.Window(window), &x, &y) == 0 {
		return image.Point{}, false
	}
	return image.Pt(int(x), int(y)), true
}
