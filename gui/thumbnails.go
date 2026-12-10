package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/widget"
)

const (
	// thumbnailMaxWidth and thumbnailMaxHeight bound an inline image; it
	// keeps its aspect ratio inside them and is never scaled up.
	thumbnailMaxWidth  = 400
	thumbnailMaxHeight = 300

	// thumbnailFallbackWidth and thumbnailFallbackHeight hold the place of
	// an image whose size is unknown until it loads.
	thumbnailFallbackWidth  = 320
	thumbnailFallbackHeight = 180
)

// thumbnail shows an inline image in a box shaped like the image itself.
type thumbnail struct {
	widget.BaseWidget

	image *canvas.Image

	// width and height are the source dimensions Discord reported, or 0
	// when unknown; then the loaded image's own size is used.
	width, height uint
}

// newThumbnail builds a thumbnail for url using the reported source size.
func newThumbnail(url string, width uint, height uint) *thumbnail {
	cached, found := lookupCachedImage(url)
	if !found {
		cached = &canvas.Image{FillMode: canvas.ImageFillContain, ScaleMode: canvas.ImageScaleSmooth}
		storeCachedImage(url, cached)

		go fetchImageInto(cached, url, thumbnailMaxWidth)
	}

	image := &thumbnail{image: cached, width: width, height: height}
	image.ExtendBaseWidget(image)

	return image
}

// MinSize is the source size scaled down to fit the thumbnail bounds.
func (image *thumbnail) MinSize() fyne.Size {
	width, height := float32(image.width), float32(image.height)

	if (width == 0 || height == 0) && image.image.Image != nil {
		bounds := image.image.Image.Bounds()
		width, height = float32(bounds.Dx()), float32(bounds.Dy())
	}

	if width == 0 || height == 0 {
		return fyne.NewSize(thumbnailFallbackWidth, thumbnailFallbackHeight)
	}

	return fitWithin(width, height, thumbnailMaxWidth, thumbnailMaxHeight)
}

// CreateRenderer draws the image filling the thumbnail box.
func (image *thumbnail) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(image.image)
}

// fitWithin scales width×height down, keeping the aspect ratio, until it
// fits inside maxWidth×maxHeight. Smaller sizes are returned unchanged.
func fitWithin(width float32, height float32, maxWidth float32, maxHeight float32) fyne.Size {
	scale := min(1, maxWidth/width, maxHeight/height)

	return fyne.NewSize(width*scale, height*scale)
}

// flowLayout places objects left to right at their MinSize, wrapping to a
// new row when the next one does not fit. Its MinSize height depends on
// the width it was last laid out at.
type flowLayout struct {
	lastWidth float32
}

// Layout wraps objects into rows across the given width.
func (flow *flowLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	flow.lastWidth = size.Width

	flow.arrange(objects, size.Width, func(object fyne.CanvasObject, position fyne.Position, objectSize fyne.Size) {
		object.Move(position)
		object.Resize(objectSize)
	})
}

// MinSize is as wide as the widest object, and as tall as the rows need
// at the last laid-out width.
func (flow *flowLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	var widest float32
	for _, object := range objects {
		if object.Visible() {
			widest = max(widest, object.MinSize().Width)
		}
	}

	height := flow.arrange(objects, max(flow.lastWidth, widest), nil)

	return fyne.NewSize(widest, height)
}

// arrange walks the rows for a width, calling place for each visible
// object when non-nil, and returns the total height.
func (flow *flowLayout) arrange(objects []fyne.CanvasObject, width float32, place func(fyne.CanvasObject, fyne.Position, fyne.Size)) float32 {
	gap := float32(4)

	var x, y, rowHeight float32
	for _, object := range objects {
		if !object.Visible() {
			continue
		}

		objectSize := object.MinSize()
		if x > 0 && x+objectSize.Width > width {
			x = 0
			y += rowHeight + gap
			rowHeight = 0
		}

		if place != nil {
			place(object, fyne.NewPos(x, y), objectSize)
		}

		x += objectSize.Width + gap
		rowHeight = max(rowHeight, objectSize.Height)
	}

	return y + rowHeight
}
