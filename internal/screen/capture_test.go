package screen

import (
	"image"
	"testing"
)

func TestSelectDisplayChoosesTheOneContainingTheAskWorkarea(t *testing.T) {
	displays := []image.Rectangle{
		image.Rect(0, 0, 1920, 1080),
		image.Rect(1920, 0, 3840, 1080),
	}

	got, err := selectDisplay(image.Rect(2300, 40, 3500, 900), displays)
	if err != nil {
		t.Fatal(err)
	}
	if got != displays[1] {
		t.Fatalf("selected %v, want %v", got, displays[1])
	}
}

func TestSelectDisplayReportsAnUnknownWorkarea(t *testing.T) {
	_, err := selectDisplay(image.Rect(5000, 0, 5100, 100), []image.Rectangle{image.Rect(0, 0, 1920, 1080)})
	if err == nil {
		t.Fatal("expected an error for a work area outside every display")
	}
}

func TestCaptureBoundsRejectsAnEmptyDisplay(t *testing.T) {
	if _, err := CaptureBounds(image.Rectangle{}); err == nil {
		t.Fatal("expected an error for empty display bounds")
	}
}
