package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	_ "golang.org/x/image/webp"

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

// imageThumbnailHeight is the height of the box a thumbnail is laid out in.
const imageThumbnailHeight = 200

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

		go fetchImageInto(cached, url, imageMaxDimension)
	}

	// The raw canvas.Image reports a near-zero MinSize until an image loads;
	// pin the thumbnail box so layout stays stable.
	return newMinSizeWrap(cached, fyne.NewSize(imageMaxDimension, imageThumbnailHeight))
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

// imageDownloadLimit caps how many bytes one image download may read, so a
// mislabeled huge file cannot exhaust memory.
const imageDownloadLimit = 32 << 20

// fetchImageInto loads url via loadImage and installs the result into
// target on the UI thread.
func fetchImageInto(target *canvas.Image, url string, limit int) {
	loaded, err := loadImage(url, limit)
	if err != nil {
		log.Printf("image load failed for %s: %v", url, err)

		return
	}

	fyne.Do(func() {
		target.Image = loaded
		target.Refresh()
	})
}

// loadImage returns the image at url, from the disk cache when present and
// otherwise downloaded (and then cached), downscaled to fit within limit
// pixels. It blocks, so call it off the UI thread.
func loadImage(url string, limit int) (image.Image, error) {
	imageFetchLimit <- struct{}{}
	defer func() { <-imageFetchLimit }()

	decoded, ok := decodeCachedImage(url)
	if !ok {
		data, err := downloadImage(url)
		if err != nil {
			return nil, err
		}

		decoded, _, err = image.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("decode: %w", err)
		}

		// Only bytes that decoded are cached, so an error page never
		// poisons the cache.
		writeImageDiskCache(url, data)
	}

	return downscaleTo(decoded, limit), nil
}

// decodeCachedImage decodes url's bytes from the disk cache, if present
// and still valid.
func decodeCachedImage(url string) (image.Image, bool) {
	data, found := readImageDiskCache(url)
	if !found {
		return nil, false
	}

	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, false
	}

	return decoded, true
}

// downloadImage fetches the raw bytes at url.
func downloadImage(url string) ([]byte, error) {
	requestContext, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	request, err := http.NewRequestWithContext(requestContext, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}

	request.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) discord-gui")

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", response.StatusCode)
	}

	return io.ReadAll(io.LimitReader(response.Body, imageDownloadLimit))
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
// attachments and embed images. Tapping one calls onOpen with its URL.
func messageImageWidgets(message discord.Message, onOpen func(url string)) []fyne.CanvasObject {
	widgets := []fyne.CanvasObject{}

	for _, attachment := range message.Attachments {
		if !isImageAttachment(attachment) {
			continue
		}

		url := attachment.URL
		if url == "" {
			url = attachment.Proxy
		}

		if url != "" {
			widgets = append(widgets, newTappableImage(newThumbnail(url, attachment.Width, attachment.Height), url, onOpen))
		}
	}

	for _, embed := range message.Embeds {
		if embed.Image == nil || embed.Image.URL == "" {
			continue
		}

		widgets = append(widgets, newTappableImage(newThumbnail(embed.Image.URL, embed.Image.Width, embed.Image.Height), embed.Image.URL, onOpen))
	}

	return widgets
}
