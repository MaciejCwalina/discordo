package main

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

const (
	// previewMaxDimension bounds the full-size image decoded for the viewer.
	previewMaxDimension = 2048

	// previewWindowFraction is how much of the window the viewer covers.
	previewWindowFraction = 0.9
)

// tappableImage wraps an image thumbnail so clicking it opens the viewer.
type tappableImage struct {
	widget.BaseWidget

	inner  fyne.CanvasObject
	url    string
	onOpen func(url string)
}

var (
	_ fyne.Tappable      = (*tappableImage)(nil)
	_ desktop.Cursorable = (*tappableImage)(nil)
)

// newTappableImage wraps inner; tapping it calls onOpen with url.
func newTappableImage(inner fyne.CanvasObject, url string, onOpen func(url string)) *tappableImage {
	image := &tappableImage{inner: inner, url: url, onOpen: onOpen}
	image.ExtendBaseWidget(image)

	return image
}

// Tapped opens the viewer for this image.
func (image *tappableImage) Tapped(*fyne.PointEvent) {
	if image.onOpen != nil {
		image.onOpen(image.url)
	}
}

// Cursor shows a pointer so thumbnails read as clickable.
func (image *tappableImage) Cursor() desktop.Cursor {
	return desktop.PointerCursor
}

// CreateRenderer draws the wrapped thumbnail.
func (image *tappableImage) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(image.inner)
}

// tapCatcher is a transparent full-size widget that reports taps; the
// viewer uses it so clicking anywhere closes it.
type tapCatcher struct {
	widget.BaseWidget

	onTap func()
}

// newTapCatcher builds a catcher calling onTap.
func newTapCatcher(onTap func()) *tapCatcher {
	catcher := &tapCatcher{onTap: onTap}
	catcher.ExtendBaseWidget(catcher)

	return catcher
}

// Tapped forwards the tap.
func (catcher *tapCatcher) Tapped(*fyne.PointEvent) {
	catcher.onTap()
}

// CreateRenderer draws nothing; the catcher only takes input.
func (catcher *tapCatcher) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(canvas.NewRectangle(color.Transparent))
}

// showImagePreview opens a modal viewer for the image at url. It starts
// with the cached thumbnail and swaps in a full-size copy once fetched.
// Clicking anywhere or pressing Escape closes it.
func (ui *chatUI) showImagePreview(url string) {
	full := &canvas.Image{FillMode: canvas.ImageFillContain, ScaleMode: canvas.ImageScaleSmooth}
	if thumbnail, found := lookupCachedImage(url); found {
		full.Image = thumbnail.Image
	}

	go fetchImageInto(full, url, previewMaxDimension)

	hint := widget.NewLabel("click or Esc to close")
	hint.Alignment = fyne.TextAlignCenter
	hint.Importance = widget.LowImportance

	windowCanvas := ui.window.Canvas()
	previousKeyHandler := windowCanvas.OnTypedKey()

	var popup *widget.PopUp
	closePreview := func() {
		popup.Hide()
		windowCanvas.SetOnTypedKey(previousKeyHandler)
	}

	background := canvas.NewRectangle(theme.Color(theme.ColorNameBackground))
	content := container.NewStack(
		background,
		container.NewBorder(nil, hint, nil, nil, full),
		newTapCatcher(closePreview),
	)

	popup = widget.NewModalPopUp(content, windowCanvas)

	windowSize := windowCanvas.Size()
	popup.Resize(fyne.NewSize(windowSize.Width*previewWindowFraction, windowSize.Height*previewWindowFraction))

	windowCanvas.SetOnTypedKey(func(event *fyne.KeyEvent) {
		if event.Name == fyne.KeyEscape {
			closePreview()

			return
		}

		if previousKeyHandler != nil {
			previousKeyHandler(event)
		}
	})

	popup.Show()
}
