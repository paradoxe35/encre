package screen

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"

	desktopshot "github.com/kbinani/screenshot"
)

// Capture encodes a PNG of the display containing the supplied desktop work area.
func Capture(workarea image.Rectangle) ([]byte, error) {
	displays := desktopshot.NumActiveDisplays()
	bounds := make([]image.Rectangle, displays)
	for i := range displays {
		bounds[i] = desktopshot.GetDisplayBounds(i)
	}
	selected, err := selectDisplay(workarea, bounds)
	if err != nil {
		return nil, fmt.Errorf("could not identify the active display: %w", err)
	}

	return CaptureBounds(selected)
}

// CaptureBounds captures and encodes the supplied display bounds as PNG.
func CaptureBounds(bounds image.Rectangle) ([]byte, error) {
	if bounds.Empty() {
		return nil, errors.New("display bounds are empty")
	}
	img, err := desktopshot.CaptureRect(bounds)
	if err != nil {
		return nil, fmt.Errorf("could not capture the display: %w", err)
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		return nil, fmt.Errorf("could not encode the display screenshot: %w", err)
	}
	return encoded.Bytes(), nil
}

func selectDisplay(workarea image.Rectangle, displays []image.Rectangle) (image.Rectangle, error) {
	selected, bestOverlap := image.Rectangle{}, 0
	for _, bounds := range displays {
		overlap := bounds.Intersect(workarea)
		if area := overlap.Dx() * overlap.Dy(); area > bestOverlap {
			selected, bestOverlap = bounds, area
		}
	}
	if bestOverlap == 0 {
		return image.Rectangle{}, errors.New("no display contains the work area")
	}
	return selected, nil
}
