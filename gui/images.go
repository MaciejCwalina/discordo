package main

import (
	"context"
	"image"
	"image/draw"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"

	"github.com/ayn2op/arikawa/v3/discord"
)

// imageCache holds decoded images keyed by source URL so re-renders serve the
// cached copy instead of refetching; entries start empty and are filled
// asynchronously.
var imageCache = struct {
	mutex   sync.Mutex
	entries map[string]*canvas.Image
}{
	entries: make(map[string]*canvas.Image),
}

// imageFetchLimit caps concurrent downloads.
var imageFetchLimit = make(chan struct{}, 4)

// imageMaxDimension bounds decoded image size to keep memory use low.
const imageMaxDimension = 320

// imageWidgetFor returns a widget showing the image at url. The first use
// kicks off a background fetch; later uses serve the cached widget.
func imageWidgetFor(url string) fyne.CanvasObject {
	if url == "" {
		return nil
	}

	cached, found := lookupCachedImage(url)

	if !found {
		cached = &canvas.Image{FillMode: canvas.ImageFillContain}
		storeCachedImage(url, cached)

		go fetchImageInto(cached, url)
	}

	// The raw canvas.Image reports a near-zero MinSize until an image loads;
	// pin the thumbnail box so layout stays stable.
	return newMinSizeWrap(cached, fyne.NewSize(imageMaxDimension, 200))
}

// lookupCachedImage returns the cached widget for url, if any.
func lookupCachedImage(url string) (*canvas.Image, bool) {
	imageCache.mutex.Lock()
	defer imageCache.mutex.Unlock()

	cached, found := imageCache.entries[url]

	return cached, found
}

// storeCachedImage records widget under url for later reuse.
func storeCachedImage(url string, widget *canvas.Image) {
	imageCache.mutex.Lock()
	defer imageCache.mutex.Unlock()

	imageCache.entries[url] = widget
}

// fetchImageInto downloads url, decodes and downscales it, then installs the
// result into target on the UI thread.
func fetchImageInto(target *canvas.Image, url string) {
	imageFetchLimit <- struct{}{}
	defer func() { <-imageFetchLimit }()

	requestContext, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	request, err := http.NewRequestWithContext(requestContext, http.MethodGet, url, nil)
	if err != nil {
		log.Printf("image request failed for %s: %v", url, err)

		return
	}

	request.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) discord-gui")

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		log.Printf("image fetch failed for %s: %v", url, err)

		return
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		log.Printf("image status %d for %s", response.StatusCode, url)

		return
	}

	decoded, _, err := image.Decode(response.Body)
	if err != nil {
		log.Printf("image decode failed for %s: %v", url, err)

		return
	}

	fyne.Do(func() {
		target.Image = downscaleTo(decoded, imageMaxDimension)
		target.Refresh()
	})

	log.Printf("image loaded %s", url)
}

// downscaleTo shrinks source so neither dimension exceeds limit, preserving
// the aspect ratio with nearest-neighbor sampling. Images already within the
// limit are returned unchanged.
func downscaleTo(source image.Image, limit int) image.Image {
	bounds := source.Bounds()
	width := bounds.Dx()
	height := bounds.Dy()

	if width <= limit && height <= limit {
		return source
	}

	scaleFactor := float64(limit) / float64(max(width, height))
	newWidth := max(1, int(float64(width)*scaleFactor))
	newHeight := max(1, int(float64(height)*scaleFactor))

	target := image.NewRGBA(image.Rect(0, 0, newWidth, newHeight))

	for targetY := range newHeight {
		sourceY := int(float64(targetY) / scaleFactor)
		for targetX := range newWidth {
			sourceX := int(float64(targetX) / scaleFactor)
			draw.Draw(target, image.Rect(targetX, targetY, targetX+1, targetY+1), source, image.Point{sourceX, sourceY}, draw.Src)
		}
	}

	return target
}

// messageImageWidgets returns inline image widgets for a message's image
// attachments and embed images.
func messageImageWidgets(message discord.Message) []fyne.CanvasObject {
	widgets := []fyne.CanvasObject{}

	if len(message.Attachments) > 0 {
		log.Printf("debug: message %s has %d attachments", message.ID, len(message.Attachments))
	}

	for _, attachment := range message.Attachments {
		if !strings.HasPrefix(attachment.ContentType, "image/") {
			continue
		}

		url := attachment.URL
		if url == "" {
			url = attachment.Proxy
		}

		if imageWidget := imageWidgetFor(url); imageWidget != nil {
			widgets = append(widgets, imageWidget)
		}
	}

	for _, embed := range message.Embeds {
		if embed.Image == nil || embed.Image.URL == "" {
			continue
		}

		if imageWidget := imageWidgetFor(embed.Image.URL); imageWidget != nil {
			widgets = append(widgets, imageWidget)
		}
	}

	return widgets
}
