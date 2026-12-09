package overlay

/*
#include <stdint.h>
void encre_frame_drag(uintptr_t window);
void encre_frame_minimize(uintptr_t window);
void encre_frame_restore(uintptr_t window);
*/
import "C"

import "image"

// Frameless reports whether a window can go without the native frame and still be moved.
func Frameless() bool { return true }

// BeginDrag hands the mouse-down being handled to macOS, which moves the window.
func BeginDrag(window uintptr) {
	if window != 0 {
		C.encre_frame_drag(C.uintptr_t(window))
	}
}

func Minimize(window uintptr) {
	if window != 0 {
		C.encre_frame_minimize(C.uintptr_t(window))
	}
}

func Restore(window uintptr) {
	if window != 0 {
		C.encre_frame_restore(C.uintptr_t(window))
	}
}

// Origin is unknown here: macOS blurs behind a window itself, so nothing is placed by it.
func Origin(uintptr) (image.Point, bool) { return image.Point{}, false }
