package ui

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
	_ "unsafe"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
)

//go:linkname destroyRenderer fyne.io/fyne/v2/internal/cache.DestroyRenderer
func destroyRenderer(wid fyne.Widget)

// expire does to a hidden window what Fyne does a minute after it was last drawn: drop every renderer.
func expire(o fyne.CanvasObject) {
	switch o := o.(type) {
	case fyne.Widget:
		for _, child := range test.WidgetRenderer(o).Objects() {
			expire(child)
		}
		destroyRenderer(o)
	case *fyne.Container:
		for _, child := range o.Objects {
			expire(child)
		}
	}
}

//go:linkname destroyExpiredRenderers fyne.io/fyne/v2/internal/cache.destroyExpiredRenderers
func destroyExpiredRenderers(now time.Time)

func heapAfterGC() uint64 {
	var stats runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&stats)
	return stats.HeapAlloc
}

func TestReopeningACardHiddenLongEnoughToDropItsRenderersKeepsNoFonts(t *testing.T) {
	card, _ := newCard(t)
	cycle := func() {
		answered(card, "What is **this**?", "Some *styled* text with `code`, a [link](https://example.com) and **bold** words.")
		card.window.Canvas().Capture()
		card.Hide()
		expire(card.window.Canvas().Content())
	}
	for range 3 {
		cycle()
	}
	before := heapAfterGC()
	const cycles = 10
	for range cycles {
		cycle()
	}
	grown := int64(heapAfterGC()) - int64(before)
	t.Logf("heap grew %.1f MB over %d reopenings", float64(grown)/(1<<20), cycles)
	if grown > 4<<20 {
		t.Fatalf("heap grew %.1f MB over %d reopenings: fonts are being parsed and kept again", float64(grown)/(1<<20), cycles)
	}
}

func TestSwitchingTheThemeBackAndForthKeepsNoFonts(t *testing.T) {
	w, _ := themeTabsWindow(t)
	// As the desktop driver does at a theme change; the test driver keeps every font instead.
	w.app.Settings().AddListener(func(fyne.Settings) {
		clearFontCache()
		resetThemeCaches()
	})
	card := NewAnswerCard(w.app)
	card.later = func(time.Duration, func()) {}
	card.animate = func(_, to fyne.Size, apply func(fyne.Size)) *fyne.Animation { apply(to); return nil }
	card.fade = func(_, to float64, apply func(float64), done func()) *fyne.Animation {
		apply(to)
		if done != nil {
			done()
		}
		return nil
	}
	answered(card, "What is **this**?", "Some *styled* text with `code` and **bold** words.")
	cycle := func(name string) {
		w.applyTheme(name)
		w.tabs.SelectIndex(1)
		w.Canvas().Capture()
		w.tabs.SelectIndex(0)
		w.Canvas().Capture()
		card.window.Canvas().Capture()
	}
	for _, name := range []string{"dark", "light", "dark"} {
		cycle(name)
	}
	before := heapAfterGC()
	const cycles = 10
	for i := range cycles {
		cycle([]string{"light", "dark"}[i%2])
	}
	grown := int64(heapAfterGC()) - int64(before)
	t.Logf("heap grew %.1f MB over %d theme changes", float64(grown)/(1<<20), cycles)
	if grown > 4<<20 {
		t.Fatalf("heap grew %.1f MB over %d theme changes: fonts are being parsed and kept again", float64(grown)/(1<<20), cycles)
	}
}

func TestStreamingManyAnswersKeepsNoMemory(t *testing.T) {
	card, _ := newCard(t)
	stream := func(n int) {
		update, _, _ := card.Open(fmt.Sprintf("question %d", n), "", func() {})
		var text strings.Builder
		for i := range 20 {
			fmt.Fprintf(&text, "- item %d of answer %d with [a link](https://example.com/%d) and `code`\n", i, n, i)
			update(text.String(), i == 19)
		}
		card.window.Canvas().Capture()
		card.Hide()
		// Fyne's cleaner, a minute on, frees the renderers of the widgets each update replaced.
		destroyExpiredRenderers(time.Now().Add(2 * time.Minute))
	}
	for i := range 3 {
		stream(i)
	}
	before, themed := heapAfterGC(), themedObjects()
	const answers = 100
	for i := range answers {
		stream(100 + i)
	}
	grown := int64(heapAfterGC()) - int64(before)
	t.Logf("heap grew %.1f MB over %d streamed answers", float64(grown)/(1<<20), answers)
	if now := themedObjects(); now > themed {
		t.Fatalf("Fyne keeps a scope for %d objects after %d answers, %d before: the ones each update replaced stay", now, answers, themed)
	}
	if grown > 2<<20 {
		t.Fatalf("heap grew %.1f MB over %d streamed answers", float64(grown)/(1<<20), answers)
	}
}

func themedObjects() (n int) {
	fyneOverrides.Range(func(_, _ any) bool { n++; return true })
	return n
}
