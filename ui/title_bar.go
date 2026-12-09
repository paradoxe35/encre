package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

const (
	titleBarHeight = 40
	titleIconSize  = 18
)

// titleBar stands in for the native one on a frameless window: pressing it drags the window.
type titleBar struct {
	widget.BaseWidget
	icon     fyne.Resource
	title    string
	drag     func()
	minimize func()
	close    func()
}

func newTitleBar(icon fyne.Resource, title string, drag, minimize, close func()) *titleBar {
	bar := &titleBar{icon: icon, title: title, drag: drag, minimize: minimize, close: close}
	bar.ExtendBaseWidget(bar)
	return bar
}

func (b *titleBar) CreateRenderer() fyne.WidgetRenderer {
	icon := canvas.NewImageFromResource(b.icon)
	icon.FillMode = canvas.ImageFillContain
	icon.SetMinSize(fyne.NewSquareSize(titleIconSize))
	name := widget.NewLabelWithStyle(b.title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	name.Truncation = fyne.TextTruncateEllipsis

	controls := container.NewHBox(
		// A centred bar: Fyne's minimize icon sits at the bottom of its box, below the cross.
		newChromeButton(theme.ContentRemoveIcon(), "Minimize", false, b.minimize),
		newChromeButton(theme.WindowCloseIcon(), "Close", true, b.close),
	)
	bar := container.NewBorder(nil, nil, container.NewCenter(icon), container.NewCenter(controls), name)
	inset := container.New(layout.NewCustomPaddedLayout(0, 0, theme.Padding()*2, theme.Padding()+2), bar)
	height := canvas.NewRectangle(color.Transparent)
	height.SetMinSize(fyne.NewSize(0, titleBarHeight))
	return widget.NewSimpleRenderer(container.NewStack(height, inset))
}

func (b *titleBar) MouseDown(event *desktop.MouseEvent) {
	if event.Button == desktop.MouseButtonPrimary && b.drag != nil {
		b.drag()
	}
}

func (b *titleBar) MouseUp(*desktop.MouseEvent) {}

// chromeButton is a title bar control; the close one turns red under the pointer, as native ones do.
type chromeButton struct {
	widget.BaseWidget
	icon    fyne.Resource
	label   string
	danger  bool
	tapped  func()
	hovered bool
}

func newChromeButton(icon fyne.Resource, label string, danger bool, tapped func()) *chromeButton {
	button := &chromeButton{icon: icon, label: label, danger: danger, tapped: tapped}
	button.ExtendBaseWidget(button)
	return button
}

func (b *chromeButton) Tapped(*fyne.PointEvent) {
	if b.tapped != nil {
		b.tapped()
	}
}

func (b *chromeButton) MouseIn(*desktop.MouseEvent) {
	b.hovered = true
	b.Refresh()
}

func (b *chromeButton) MouseMoved(*desktop.MouseEvent) {}

func (b *chromeButton) MouseOut() {
	b.hovered = false
	b.Refresh()
}

func (b *chromeButton) CreateRenderer() fyne.WidgetRenderer {
	r := &chromeButtonRenderer{
		button:     b,
		background: canvas.NewRectangle(color.Transparent),
		icon:       canvas.NewImageFromResource(theme.NewThemedResource(b.icon)),
	}
	r.icon.FillMode = canvas.ImageFillContain
	r.Refresh()
	return r
}

type chromeButtonRenderer struct {
	button     *chromeButton
	background *canvas.Rectangle
	icon       *canvas.Image
}

const (
	chromeButtonWidth  = 40
	chromeButtonHeight = 28
	chromeIconSize     = 16
)

func (r *chromeButtonRenderer) Layout(size fyne.Size) {
	r.background.Resize(size)
	r.icon.Resize(fyne.NewSquareSize(chromeIconSize))
	r.icon.Move(fyne.NewPos((size.Width-chromeIconSize)/2, (size.Height-chromeIconSize)/2))
}

func (r *chromeButtonRenderer) MinSize() fyne.Size {
	return fyne.NewSize(chromeButtonWidth, chromeButtonHeight)
}

func (r *chromeButtonRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.background, r.icon}
}

func (r *chromeButtonRenderer) Destroy() {}

func (r *chromeButtonRenderer) Refresh() {
	th := theme.CurrentForWidget(r.button)
	variant := fyne.CurrentApp().Settings().ThemeVariant()
	r.background.CornerRadius = th.Size(theme.SizeNameInputRadius)
	r.background.FillColor = color.Transparent
	iconColor := theme.ColorNameForeground
	if r.button.hovered {
		r.background.FillColor = th.Color(theme.ColorNameHover, variant)
		if r.button.danger {
			r.background.FillColor = closeHover
			iconColor = theme.ColorNameForegroundOnPrimary
		}
	}
	r.icon.Resource = theme.NewColoredResource(r.button.icon, iconColor)
	r.background.Refresh()
	r.icon.Refresh()
}

// closeHover is the red native title bars use, white on it reaching 4.5:1.
var closeHover = hex(0xc42b1c)
