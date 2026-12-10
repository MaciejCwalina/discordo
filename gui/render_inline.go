package main

import (
	"image"
	"net/url"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// bareURLPrefixes are the schemes Discord auto-links in plain text.
var bareURLPrefixes = []string{"https://", "http://"}

// bareURLLength returns how many bytes of text form an auto-linked URL at
// its start, or 0 when text does not start with one. The URL runs to the
// next whitespace; trailing sentence punctuation is left out, and a closing
// parenthesis only counts when the URL opened one (Wikipedia-style links).
func bareURLLength(text string) int {
	hasScheme := false
	for _, prefix := range bareURLPrefixes {
		if len(text) > len(prefix) && strings.EqualFold(text[:len(prefix)], prefix) {
			hasScheme = true

			break
		}
	}

	if !hasScheme {
		return 0
	}

	end := strings.IndexFunc(text, func(character rune) bool {
		return character == ' ' || character == '\t' || character == '\n' || character == '<' || character == '>' || character == '"'
	})
	if end < 0 {
		end = len(text)
	}

	candidate := text[:end]
	for len(candidate) > 0 {
		last := candidate[len(candidate)-1]

		if strings.IndexByte(".,:;!?'*_~|", last) >= 0 {
			candidate = candidate[:len(candidate)-1]

			continue
		}

		if last == ')' && strings.Count(candidate, "(") < strings.Count(candidate, ")") {
			candidate = candidate[:len(candidate)-1]

			continue
		}

		break
	}

	// A bare scheme with nothing after it is not a link.
	for _, prefix := range bareURLPrefixes {
		if strings.EqualFold(candidate, prefix) {
			return 0
		}
	}

	return len(candidate)
}

// hyperlinkSegmentFor builds a clickable link segment showing label and
// opening target in the browser. It returns nil for anything that is not
// an absolute http(s) URL, so callers fall back to plain text.
func hyperlinkSegmentFor(label string, target string) *widget.HyperlinkSegment {
	parsed, err := url.Parse(target)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil
	}

	return &widget.HyperlinkSegment{Text: label, URL: parsed}
}

// customEmojiURL returns the CDN image for a custom emoji. Animated emoji
// are fetched as PNG too, which yields their first frame.
func customEmojiURL(emojiID string) string {
	return "https://cdn.discordapp.com/emojis/" + emojiID + ".png?size=48"
}

// emojiImages holds decoded custom emoji shared by every place they show.
// Unlike the thumbnail cache, each placement gets its own canvas.Image: one
// canvas object cannot sit at several positions in the tree at once.
var emojiImages = struct {
	mutex   sync.Mutex
	entries map[string]*emojiImageEntry
}{
	entries: make(map[string]*emojiImageEntry),
}

// emojiImageEntry is one emoji's decoded image, or the placements waiting
// for it while the fetch runs.
type emojiImageEntry struct {
	image   image.Image
	waiting []*canvas.Image
	failed  bool
}

// emojiImageMaxDimension bounds the decoded emoji size.
const emojiImageMaxDimension = 48

// fillEmojiImage installs the emoji at url into target, now when it is
// cached, or once the background fetch finishes.
func fillEmojiImage(target *canvas.Image, url string) {
	emojiImages.mutex.Lock()
	defer emojiImages.mutex.Unlock()

	entry, found := emojiImages.entries[url]
	if found {
		if entry.image != nil {
			target.Image = entry.image
		} else if !entry.failed && !slices.Contains(entry.waiting, target) {
			// Update runs on every refresh; register each placement once.
			entry.waiting = append(entry.waiting, target)
		}

		return
	}

	entry = &emojiImageEntry{waiting: []*canvas.Image{target}}
	emojiImages.entries[url] = entry

	go func() {
		loaded, err := loadImage(url, emojiImageMaxDimension)

		emojiImages.mutex.Lock()
		waiting := entry.waiting
		entry.waiting = nil
		entry.image = loaded
		entry.failed = err != nil
		emojiImages.mutex.Unlock()

		if err != nil {
			return
		}

		fyne.Do(func() {
			for _, placement := range waiting {
				placement.Image = loaded
				placement.Refresh()
			}
		})
	}()
}

// emojiSegment is an inline RichText segment drawing a custom emoji as a
// small image sized to the text line.
type emojiSegment struct {
	name string
	url  string
}

var _ widget.RichTextSegment = (*emojiSegment)(nil)

// Inline keeps the emoji flowing with the surrounding text.
func (segment *emojiSegment) Inline() bool {
	return true
}

// Textual is the :name: form, used when the text is copied.
func (segment *emojiSegment) Textual() string {
	return ":" + segment.name + ":"
}

// Visual creates the image placement for this emoji.
func (segment *emojiSegment) Visual() fyne.CanvasObject {
	emoji := &canvas.Image{FillMode: canvas.ImageFillContain, ScaleMode: canvas.ImageScaleSmooth}
	segment.Update(emoji)

	return emoji
}

// Update sizes the placement to the current text line and fills it.
func (segment *emojiSegment) Update(object fyne.CanvasObject) {
	emoji, ok := object.(*canvas.Image)
	if !ok {
		return
	}

	side := emojiInlineSize()
	emoji.SetMinSize(fyne.NewSize(side, side))

	if emoji.Image == nil {
		fillEmojiImage(emoji, segment.url)
	}
}

// Select is a no-op: emoji are not selectable.
func (segment *emojiSegment) Select(fyne.Position, fyne.Position) {}

// SelectedText is always empty: emoji are not selectable.
func (segment *emojiSegment) SelectedText() string {
	return ""
}

// Unselect is a no-op: emoji are not selectable.
func (segment *emojiSegment) Unselect() {}

// emojiInlineSize is the square size of an inline emoji: one text line
// tall, so emoji do not stretch the row.
func emojiInlineSize() float32 {
	return fyne.MeasureText("M", theme.TextSize(), fyne.TextStyle{Monospace: true}).Height
}

// spoilerMaskRune replaces every visible character of hidden spoiler text.
const spoilerMaskRune = '█'

// spoilerMask hides text behind blocks of the same width, keeping spaces
// and line breaks so the line wraps the same way once revealed.
func spoilerMask(text string) string {
	masked := strings.Builder{}
	masked.Grow(utf8.RuneCountInString(text) * utf8.RuneLen(spoilerMaskRune))

	for _, character := range text {
		if character == ' ' || character == '\n' {
			masked.WriteRune(character)

			continue
		}

		masked.WriteRune(spoilerMaskRune)
	}

	return masked.String()
}

// spoilerGroup tracks every spoiler in one message so a click anywhere on
// a spoiler line reveals (or re-hides) all of them together.
type spoilerGroup struct {
	revealed bool
	spoilers []*spoilerText
}

// spoilerText is one spoiler span and the RichText that draws it.
type spoilerText struct {
	segment  *widget.TextSegment
	hidden   string
	richText *widget.RichText
}

// add creates the masked segment for a spoiler holding text. The caller
// attaches the RichText via claim once the line is built.
func (group *spoilerGroup) add(text string) *widget.TextSegment {
	segment := &widget.TextSegment{
		Text:  spoilerMask(text),
		Style: widget.RichTextStyle{Inline: true, ColorName: theme.ColorNameDisabled},
	}
	group.spoilers = append(group.spoilers, &spoilerText{segment: segment, hidden: text})

	return segment
}

// claim attaches richText to the spoilers added since the last claim and
// reports whether there were any, i.e. whether the line needs a tap target.
func (group *spoilerGroup) claim(richText *widget.RichText) bool {
	claimed := false

	for _, spoiler := range group.spoilers {
		if spoiler.richText == nil {
			spoiler.richText = richText
			claimed = true
		}
	}

	return claimed
}

// toggle flips every spoiler in the message between hidden and shown.
func (group *spoilerGroup) toggle() {
	group.revealed = !group.revealed

	refreshed := map[*widget.RichText]bool{}
	for _, spoiler := range group.spoilers {
		if group.revealed {
			spoiler.segment.Text = spoiler.hidden
			spoiler.segment.Style.ColorName = theme.ColorNameForeground
		} else {
			spoiler.segment.Text = spoilerMask(spoiler.hidden)
			spoiler.segment.Style.ColorName = theme.ColorNameDisabled
		}

		if spoiler.richText != nil && !refreshed[spoiler.richText] {
			refreshed[spoiler.richText] = true
			spoiler.richText.Refresh()
		}
	}
}

// spoilerLine wraps a RichText line containing spoilers; clicking it
// toggles the message's spoilers. Links inside still take their own clicks
// because Fyne delivers a tap to the innermost tappable object.
type spoilerLine struct {
	widget.BaseWidget

	richText *widget.RichText
	group    *spoilerGroup
}

var (
	_ fyne.Tappable      = (*spoilerLine)(nil)
	_ desktop.Cursorable = (*spoilerLine)(nil)
)

// newSpoilerLine wraps richText so tapping it toggles group.
func newSpoilerLine(richText *widget.RichText, group *spoilerGroup) *spoilerLine {
	line := &spoilerLine{richText: richText, group: group}
	line.ExtendBaseWidget(line)

	return line
}

// Tapped reveals or re-hides the spoilers.
func (line *spoilerLine) Tapped(*fyne.PointEvent) {
	line.group.toggle()
}

// Cursor shows a pointer so hidden text reads as clickable.
func (line *spoilerLine) Cursor() desktop.Cursor {
	return desktop.PointerCursor
}

// CreateRenderer draws the wrapped line.
func (line *spoilerLine) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(line.richText)
}
