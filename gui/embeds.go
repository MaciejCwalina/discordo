package main

import (
	"image/color"
	"net/url"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/discord"
)

// embedAccentBarWidth is the pixel width of the colored accent bar drawn
// along the left edge of an embed card.
const embedAccentBarWidth = 4

// newEmbedColorAccent builds the thin colored bar drawn along an embed
// card's left edge. Its width is fixed; the parent border container
// stretches it to the full height of the card. A null color falls back
// to Discord's default embed color.
func newEmbedColorAccent(accentColor discord.Color) *canvas.Rectangle {
	if accentColor == discord.NullColor {
		accentColor = discord.DefaultEmbedColor
	}

	red, green, blue := accentColor.RGB()
	accentBar := canvas.NewRectangle(color.RGBA{R: red, G: green, B: blue, A: 0xff})
	accentBar.SetMinSize(fyne.NewSize(embedAccentBarWidth, 0))
	return accentBar
}

// embedWidgets renders message embeds as cards. Each embed becomes one
// card: a colored accent bar, a bold title (a hyperlink when the embed
// carries a URL), the author name, wrapped description text, field
// rows, and an optional footer/timestamp line. Image fetching is out of
// scope; an image URL is shown as small dim text instead.
func embedWidgets(embeds []discord.Embed) []fyne.CanvasObject {
	if len(embeds) == 0 {
		return nil
	}

	cards := make([]fyne.CanvasObject, 0, len(embeds))
	for _, embed := range embeds {
		cards = append(cards, embedCardWidget(embed))
	}

	return cards
}

// embedCardWidget assembles a single embed card.
func embedCardWidget(embed discord.Embed) fyne.CanvasObject {
	cardParts := make([]fyne.CanvasObject, 0, 6)

	cardParts = append(cardParts, embedTitleWidget(embed.Title, embed.URL))

	if embed.Author != nil && embed.Author.Name != "" {
		authorLabel := widget.NewLabel(embed.Author.Name)
		authorLabel.Truncation = fyne.TextTruncateEllipsis
		cardParts = append(cardParts, authorLabel)
	}

	if embed.Description != "" {
		cardParts = append(cardParts, wrappedLabel(embed.Description))
	}

	for _, field := range embed.Fields {
		cardParts = append(cardParts, embedFieldRowWidget(field))
	}

	if footerLine := embedFooterLine(embed); footerLine != "" {
		footerLabel := wrappedLabel(footerLine)
		footerLabel.Importance = widget.LowImportance
		cardParts = append(cardParts, footerLabel)
	}

	if embed.Image != nil && embed.Image.URL != "" {
		imageLabel := widget.NewLabel(string(embed.Image.URL))
		imageLabel.Truncation = fyne.TextTruncateEllipsis
		imageLabel.Importance = widget.LowImportance
		cardParts = append(cardParts, imageLabel)
	}

	cardBody := container.NewVBox(cardParts...)
	card := container.NewBorder(nil, nil, newEmbedColorAccent(embed.Color), nil, cardBody)
	return container.NewPadded(card)
}

// embedTitleWidget renders the embed title in bold, as a hyperlink when
// the embed carries a URL. An unparseable URL degrades to plain bold text.
func embedTitleWidget(title string, link discord.URL) fyne.CanvasObject {
	boldStyle := fyne.TextStyle{Bold: true}

	plainTitle := func() fyne.CanvasObject {
		titleLabel := widget.NewLabelWithStyle(title, fyne.TextAlignLeading, boldStyle)
		titleLabel.Wrapping = fyne.TextWrapWord

		return titleLabel
	}

	if link == "" {
		return plainTitle()
	}

	parsedURL, err := url.Parse(string(link))
	if err != nil {
		return plainTitle()
	}

	titleLink := widget.NewHyperlinkWithStyle(title, parsedURL, fyne.TextAlignLeading, boldStyle)
	titleLink.Wrapping = fyne.TextWrapWord

	return titleLink
}

// wrappedLabel is a word-wrapping label. Card text must wrap: an unwrapped
// label's MinSize is its full text width, which widens the whole window.
func wrappedLabel(text string) *widget.Label {
	label := widget.NewLabel(text)
	label.Wrapping = fyne.TextWrapWord

	return label
}

// embedFieldRowWidget renders one embed field as a bold name above its
// wrapped value.
func embedFieldRowWidget(field discord.EmbedField) fyne.CanvasObject {
	nameLabel := widget.NewLabelWithStyle(field.Name, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	return container.NewVBox(nameLabel, wrappedLabel(field.Value))
}

// embedFooterLine combines the footer text and timestamp into one line,
// or returns an empty string when neither is present.
func embedFooterLine(embed discord.Embed) string {
	footerText := ""
	if embed.Footer != nil {
		footerText = embed.Footer.Text
	}

	timestampText := ""
	if embed.Timestamp.IsValid() {
		timestampText = embed.Timestamp.Time().Format(time.RFC3339)
	}

	switch {
	case footerText != "" && timestampText != "":
		return footerText + " • " + timestampText
	case footerText != "":
		return footerText
	default:
		return timestampText
	}
}
