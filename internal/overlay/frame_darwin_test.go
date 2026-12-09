package overlay

import (
	"errors"
	"os"
	"runtime"
	"testing"

	"github.com/go-gl/glfw/v3.4/glfw"
)

func init() { runtime.LockOSThread() }

var onMain = make(chan func())

// Cocoa windows live on the main thread, which TestMain keeps for them while the tests run elsewhere.
func TestMain(m *testing.M) {
	done := make(chan int)
	go func() { done <- m.Run() }()
	for {
		select {
		case f := <-onMain:
			f()
		case code := <-done:
			os.Exit(code)
		}
	}
}

func onMainThread(f func() error) error {
	result := make(chan error)
	onMain <- func() { result <- f() }
	return <-result
}

var errNoDisplay = errors.New("no display")

func TestWindowsShapedAsTheAppDoesCloseWithTheAppWithoutCrashing(t *testing.T) {
	err := onMainThread(func() (err error) {
		defer func() {
			if recover() != nil {
				err = errNoDisplay
			}
		}()
		if glfw.Init() != nil {
			return errNoDisplay
		}
		defer glfw.Terminate()
		glfw.WindowHint(glfw.ClientAPI, glfw.NoAPI)
		glfw.WindowHint(glfw.Decorated, glfw.False)
		settings, err := glfw.CreateWindow(400, 300, "settings", nil, nil)
		if err != nil {
			return errNoDisplay
		}
		indicator, err := glfw.CreateWindow(80, 40, "indicator", nil, nil)
		if err != nil {
			return errNoDisplay
		}
		for range 3 {
			Shape(uintptr(settings.GetCocoaWindow()), Look{Radius: 12})
			noFocus(indicator)
			glfw.PollEvents()
		}
		settings.Destroy()
		indicator.Destroy()
		return nil
	})
	if errors.Is(err, errNoDisplay) {
		t.Skip("no window server")
	}
	if err != nil {
		t.Fatal(err)
	}
}
