package ui

import (
	"sync"
	_ "unsafe"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/widget"
	"github.com/go-text/typesetting/shaping"
)

// themeScope themes what it holds as container.ThemeOverride does, with one scope for each theme.
// ThemeOverride makes a new scope whenever its renderer is made again, which Fyne does once a hidden
// window's renderers expire, and Fyne parses and keeps every font again for each scope.
type themeScope struct {
	widget.BaseWidget
	Content fyne.CanvasObject
	Theme   fyne.Theme

	// anchor holds the scope: Fyne forgets the scopes of widgets whose renderers expire, not of a rectangle.
	anchor *canvas.Rectangle
	scoped fyne.Theme
}

func newThemeScope(content fyne.CanvasObject, th fyne.Theme) *themeScope {
	s := &themeScope{Content: content, Theme: th, anchor: &canvas.Rectangle{}}
	s.ExtendBaseWidget(s)
	s.scope()
	content.Refresh()
	return s
}

// scope frees the fonts of the theme it replaces, which no scope uses any more.
func (s *themeScope) scope() {
	var replaced any
	if s.scoped != s.Theme {
		if s.scoped != nil {
			replaced, _ = fyneOverrides.Load(s.anchor)
			forgetFonts()
		}
		overrideTheme(s.anchor, s.Theme)
		s.scoped = s.Theme
	}
	themeLikeParent(s.Content, s.anchor)
	s.forgetGone(replaced)
}

// forgetGone drops what Fyne keeps of this scope for objects no longer shown in it: Fyne forgets a
// widget once its renderer goes, but never a text or shape, and every update of an answer makes new ones.
func (s *themeScope) forgetGone(replaced any) {
	current, ok := fyneOverrides.Load(s.anchor)
	if !ok {
		return
	}
	shown := map[any]bool{s.anchor: true}
	var walk func(o fyne.CanvasObject)
	walk = func(o fyne.CanvasObject) {
		shown[o] = true
		switch o := o.(type) {
		case fyne.Widget:
			if r, ok := cachedRenderer(o); ok {
				for _, child := range r.Objects() {
					walk(child)
				}
			}
		case *fyne.Container:
			for _, child := range o.Objects {
				walk(child)
			}
		}
	}
	walk(s.Content)
	fyneOverrides.Range(func(o, scope any) bool {
		if (scope == current || (replaced != nil && scope == replaced)) && !shown[o] {
			fyneOverrides.Delete(o)
		}
		return true
	})
}

func (s *themeScope) CreateRenderer() fyne.WidgetRenderer {
	s.scope()
	return &themeScopeRenderer{scope: s, objects: []fyne.CanvasObject{s.Content}}
}

func (s *themeScope) Refresh() {
	s.scope()
	s.Content.Refresh()
	s.BaseWidget.Refresh()
}

// SetDeviceIsMobile marks a scope of its own, which Fyne leaves alone when theming an outer one.
func (s *themeScope) SetDeviceIsMobile(bool) {}

type themeScopeRenderer struct {
	scope   *themeScope
	objects []fyne.CanvasObject
}

func (r *themeScopeRenderer) Layout(size fyne.Size) {
	pushRenderingTheme(r.scope.Theme)
	defer popRenderingTheme()
	r.scope.Content.Resize(size)
}

func (r *themeScopeRenderer) MinSize() fyne.Size {
	pushRenderingTheme(r.scope.Theme)
	defer popRenderingTheme()
	return r.scope.Content.MinSize()
}

func (r *themeScopeRenderer) Objects() []fyne.CanvasObject { return r.objects }

func (r *themeScopeRenderer) Refresh() { r.objects[0] = r.scope.Content }

func (r *themeScopeRenderer) Destroy() {}

// forgetFonts drops the fonts Fyne parsed, with the shaper that shaped them: go-text's keeps a plan
// for every face it ever shaped, so a face parsed again would leave the old one held for good.
// Only the main goroutine shapes text, which is where this runs.
func forgetFonts() {
	clearFontCache()
	fyneShaper = &shaping.HarfbuzzShaper{}
}

// fyneOverrides is the scope Fyne keeps for each themed object, an async.Map: a sync.Map within.
//
//go:linkname fyneOverrides fyne.io/fyne/v2/internal/cache.overrides
var fyneOverrides struct{ sync.Map }

//go:linkname fyneShaper fyne.io/fyne/v2/internal/painter.shaper
var fyneShaper *shaping.HarfbuzzShaper

//go:linkname overrideTheme fyne.io/fyne/v2/internal/cache.OverrideTheme
func overrideTheme(o fyne.CanvasObject, th fyne.Theme)

//go:linkname clearFontCache fyne.io/fyne/v2/internal/painter.ClearFontCache
func clearFontCache()

//go:linkname pushRenderingTheme fyne.io/fyne/v2/internal/theme.PushRenderingTheme
func pushRenderingTheme(th fyne.Theme)

//go:linkname popRenderingTheme fyne.io/fyne/v2/internal/theme.PopRenderingTheme
func popRenderingTheme()
