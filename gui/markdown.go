package main

import (
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// markdownRenderer carries per-message context through markdown rendering:
// how to name mentions, and the message's spoilers so one click reveals
// them all.
type markdownRenderer struct {
	// resolver names mentions; nil renders generic placeholders.
	resolver mentionResolver

	spoilers *spoilerGroup
}

// markdownWidgets renders Discord markdown content into widgets without
// mention resolution; mentions show as placeholders.
func markdownWidgets(content string) []fyne.CanvasObject {
	return markdownWidgetsFor(content, nil)
}

// markdownWidgetsFor renders Discord markdown content into widgets,
// resolving mentions through resolver (which may be nil).
//
// The supported subset is: **bold**, *italic*, __underline__,
// ~~strikethrough~~, `inline code`, ``` fenced code blocks, ||spoiler||
// (hidden until clicked), [text](url) and bare http(s) links (clickable),
// > blockquotes, - and * bullet lists, 1. ordered lists, # through ######
// headings, <@id>, <@&id>, <#id>, @everyone/@here, <t:unix:style> and
// </command:id> mentions, and <:name:id> custom emoji (inline images).
// Anything else degrades to literal text.
func markdownWidgetsFor(content string, resolver mentionResolver) []fyne.CanvasObject {
	renderer := &markdownRenderer{resolver: resolver, spoilers: &spoilerGroup{}}

	return renderer.widgets(content)
}

// widgets renders the whole content, block by block.
func (renderer *markdownRenderer) widgets(content string) []fyne.CanvasObject {
	widgets := []fyne.CanvasObject{}
	lines := strings.Split(content, "\n")

	for lineIndex := 0; lineIndex < len(lines); {
		line := lines[lineIndex]
		trimmedLine := strings.TrimSpace(line)

		switch {
		case trimmedLine == "":
			lineIndex++

		case strings.HasPrefix(trimmedLine, "```"):
			codeWidget, nextIndex := fencedCodeWidget(lines, lineIndex)
			widgets = append(widgets, codeWidget)
			lineIndex = nextIndex

		case markdownHeadingPattern.MatchString(trimmedLine):
			headingText := markdownHeadingPattern.ReplaceAllString(trimmedLine, "$1")
			widgets = append(widgets, renderer.headingWidget(headingText))
			lineIndex++

		case strings.HasPrefix(trimmedLine, ">"):
			quoteWidgets, nextIndex := renderer.blockQuoteWidgets(lines, lineIndex)
			widgets = append(widgets, quoteWidgets...)
			lineIndex = nextIndex

		case markdownBulletPattern.MatchString(trimmedLine):
			itemText := markdownBulletPattern.ReplaceAllString(trimmedLine, "$1")
			widgets = append(widgets, renderer.inlineTextWidget("• "+itemText))
			lineIndex++

		case markdownOrderedPattern.MatchString(trimmedLine):
			widgets = append(widgets, renderer.inlineTextWidget(trimmedLine))
			lineIndex++

		default:
			widgets = append(widgets, renderer.inlineTextWidget(line))
			lineIndex++
		}
	}

	return widgets
}

// fencedCodeWidget renders a ``` fenced code block starting at startIndex
// and returns the widget plus the index of the first line after the fence.
// An unterminated fence runs to the end of the content.
func fencedCodeWidget(lines []string, startIndex int) (fyne.CanvasObject, int) {
	var codeLines []string

	lineIndex := startIndex + 1
	for ; lineIndex < len(lines); lineIndex++ {
		if strings.TrimSpace(lines[lineIndex]) == "```" {
			lineIndex++
			break
		}

		codeLines = append(codeLines, lines[lineIndex])
	}

	label := widget.NewLabel(strings.Join(codeLines, "\n"))
	label.TextStyle = fyne.TextStyle{Monospace: true}
	label.Wrapping = fyne.TextWrapWord

	return codeBlockWidget(label), lineIndex
}

// headingWidget renders a heading line as bold, enlarged text with inline
// markdown (mentions, links, emoji) still applied.
func (renderer *markdownRenderer) headingWidget(text string) fyne.CanvasObject {
	segments := renderer.inlineSegments(text)
	for _, segment := range segments {
		textSegment, ok := segment.(*widget.TextSegment)
		if !ok {
			continue
		}

		textSegment.Style.TextStyle.Bold = true
		textSegment.Style.SizeName = theme.SizeNameHeadingText
	}

	return renderer.lineWidget(segments)
}

// blockQuoteWidgets renders consecutive ">" lines starting at startIndex as
// dimmed text and returns the widgets plus the index of the first line
// after the quote.
func (renderer *markdownRenderer) blockQuoteWidgets(lines []string, startIndex int) ([]fyne.CanvasObject, int) {
	var widgets []fyne.CanvasObject

	lineIndex := startIndex
	for ; lineIndex < len(lines); lineIndex++ {
		trimmedLine := strings.TrimSpace(lines[lineIndex])
		if !strings.HasPrefix(trimmedLine, ">") {
			break
		}

		quoteText := strings.TrimPrefix(trimmedLine, ">")
		quoteText = strings.TrimPrefix(quoteText, " ")

		segments := renderer.inlineSegments(quoteText)
		for _, segment := range segments {
			textSegment, ok := segment.(*widget.TextSegment)

			// Mentions and spoilers keep their own colors.
			if !ok || textSegment.Style.ColorName != "" {
				continue
			}

			textSegment.Style.ColorName = theme.ColorNamePlaceHolder
		}

		widgets = append(widgets, renderer.lineWidget(segments))
	}

	return widgets, lineIndex
}

// inlineTextWidget renders a single line of text with inline Discord
// markdown applied as styled RichText segments.
func (renderer *markdownRenderer) inlineTextWidget(text string) fyne.CanvasObject {
	return renderer.lineWidget(renderer.inlineSegments(text))
}

// lineWidget builds a wrapping RichText from segments. A line holding
// spoilers is wrapped so clicking it reveals them.
func (renderer *markdownRenderer) lineWidget(segments []widget.RichTextSegment) fyne.CanvasObject {
	richText := widget.NewRichText(segments...)
	richText.Wrapping = fyne.TextWrapWord

	if renderer.spoilers.claim(richText) {
		return newSpoilerLine(richText, renderer.spoilers)
	}

	return richText
}

// inlineSegments parses Discord inline markdown from text into RichText
// segments. Unrecognized or unclosed syntax degrades to literal text.
func (renderer *markdownRenderer) inlineSegments(text string) []widget.RichTextSegment {
	var segments []widget.RichTextSegment
	plainText := strings.Builder{}

	flushPlainText := func() {
		if plainText.Len() == 0 {
			return
		}

		segments = append(segments, &widget.TextSegment{Text: plainText.String(), Style: widget.RichTextStyle{Inline: true}})
		plainText.Reset()
	}

	for len(text) > 0 {
		if text[0] == '\\' && len(text) > 1 && isMarkdownPunctuation(text[1]) {
			plainText.WriteByte(text[1])
			text = text[2:]

			continue
		}

		if segment, length, found := bareLinkSegment(text, plainText.String()); found {
			flushPlainText()
			segments = append(segments, segment)
			text = text[length:]

			continue
		}

		if segment, length, found := codeSpanSegment(text); found {
			flushPlainText()
			segments = append(segments, segment)
			text = text[length:]

			continue
		}

		if segment, length, found := styledSpan(text, "**", markdownBoldStyle); found {
			flushPlainText()
			segments = append(segments, segment)
			text = text[length:]

			continue
		}

		if segment, length, found := styledSpan(text, "__", markdownUnderlineStyle); found {
			flushPlainText()
			segments = append(segments, segment)
			text = text[length:]

			continue
		}

		if segment, length, found := styledSpan(text, "~~", markdownStrikethroughStyle); found {
			flushPlainText()
			segments = append(segments, segment)
			text = text[length:]

			continue
		}

		if segment, length, found := styledSpan(text, "*", markdownItalicStyle); found {
			flushPlainText()
			segments = append(segments, segment)
			text = text[length:]

			continue
		}

		if segment, length, found := renderer.spoilerSegment(text); found {
			flushPlainText()
			segments = append(segments, segment)
			text = text[length:]

			continue
		}

		if segment, length, found := linkSegment(text); found {
			flushPlainText()
			segments = append(segments, segment)
			text = text[length:]

			continue
		}

		if segment, length, found := renderer.mentionSegment(text, plainText.String()); found {
			flushPlainText()
			segments = append(segments, segment)
			text = text[length:]

			continue
		}

		plainText.WriteByte(text[0])
		text = text[1:]
	}

	flushPlainText()

	return segments
}

// styledSpan matches delimiter+content+delimiter at the start of text and
// returns a segment carrying the given style. It reports not-found when the
// delimiter is absent, unclosed, or wraps empty content.
func styledSpan(text string, delimiter string, style widget.RichTextStyle) (*widget.TextSegment, int, bool) {
	if !strings.HasPrefix(text, delimiter) {
		return nil, 0, false
	}

	endIndex := strings.Index(text[len(delimiter):], delimiter)
	if endIndex < 0 {
		return nil, 0, false
	}

	inner := text[len(delimiter) : len(delimiter)+endIndex]
	if inner == "" {
		return nil, 0, false
	}

	consumed := len(delimiter) + endIndex + len(delimiter)

	return &widget.TextSegment{Text: inner, Style: style}, consumed, true
}

// codeSpanSegment matches `content` at the start of text and returns a
// monospace segment with the content rendered literally.
func codeSpanSegment(text string) (*widget.TextSegment, int, bool) {
	return styledSpan(text, "`", widget.RichTextStyle{Inline: true, TextStyle: fyne.TextStyle{Monospace: true}})
}

// spoilerSegment matches ||content|| at the start of text and returns a
// masked segment registered with the message's spoiler group.
func (renderer *markdownRenderer) spoilerSegment(text string) (*widget.TextSegment, int, bool) {
	span, length, found := styledSpan(text, "||", widget.RichTextStyle{})
	if !found {
		return nil, 0, false
	}

	return renderer.spoilers.add(span.Text), length, true
}

// linkSegment matches [text](url) at the start of text and returns a
// clickable segment showing only the link text. A target that is not an
// http(s) URL degrades to link-colored text.
func linkSegment(text string) (widget.RichTextSegment, int, bool) {
	match := markdownLinkPattern.FindStringSubmatchIndex(text)
	if match == nil || match[0] != 0 {
		return nil, 0, false
	}

	linkText := text[match[2]:match[3]]
	linkTarget := text[match[4]:match[5]]

	if linkText == "" {
		linkText = linkTarget
	}

	if hyperlink := hyperlinkSegmentFor(linkText, linkTarget); hyperlink != nil {
		return hyperlink, match[1], true
	}

	return &widget.TextSegment{
		Text:  linkText,
		Style: widget.RichTextStyle{Inline: true, ColorName: theme.ColorNameHyperlink, TextStyle: fyne.TextStyle{Underline: true}},
	}, match[1], true
}

// bareLinkSegment matches an auto-linked http(s) URL, or one wrapped in
// <...> to suppress its embed, at the start of text. preceding is the plain
// text already consumed on this line; a URL glued to a word is not linked.
func bareLinkSegment(text string, preceding string) (widget.RichTextSegment, int, bool) {
	if strings.HasPrefix(text, "<") {
		closing := strings.IndexByte(text, '>')
		if closing > 1 && bareURLLength(text[1:closing]) == closing-1 {
			if hyperlink := hyperlinkSegmentFor(text[1:closing], text[1:closing]); hyperlink != nil {
				return hyperlink, closing + 1, true
			}
		}

		return nil, 0, false
	}

	if endsInWordCharacter(preceding) {
		return nil, 0, false
	}

	length := bareURLLength(text)
	if length == 0 {
		return nil, 0, false
	}

	hyperlink := hyperlinkSegmentFor(text[:length], text[:length])
	if hyperlink == nil {
		return nil, 0, false
	}

	return hyperlink, length, true
}

// mentionSegment matches mentions and custom emoji at the start of text:
// users, roles and channels resolve to names through the renderer's
// resolver, and custom emoji become inline images. preceding is the plain
// text before it on this line, so "me@here.com" is not a mention.
func (renderer *markdownRenderer) mentionSegment(text string, preceding string) (widget.RichTextSegment, int, bool) {
	if match := markdownCustomEmojiPattern.FindStringSubmatch(text); match != nil {
		return &emojiSegment{name: match[1], url: customEmojiURL(match[2])}, len(match[0]), true
	}

	if strings.HasPrefix(text, "@") && endsInWordCharacter(preceding) {
		return nil, 0, false
	}

	mention, found := parseMention(text)
	if !found {
		return nil, 0, false
	}

	display, self := mentionDisplay(mention, renderer.resolver, time.Now())

	return &widget.TextSegment{Text: display, Style: mentionStyle(mention, self)}, mention.length, true
}

// endsInWordCharacter reports whether text ends in a letter, digit or
// underscore.
func endsInWordCharacter(text string) bool {
	if text == "" {
		return false
	}

	last, _ := utf8.DecodeLastRuneInString(text)

	return last == '_' || unicode.IsLetter(last) || unicode.IsDigit(last)
}

// isMarkdownPunctuation reports whether the byte can be escaped with a
// backslash in Discord markdown.
func isMarkdownPunctuation(character byte) bool {
	return strings.ContainsRune(`\*_~<>|`+"`", rune(character))
}

var (
	markdownHeadingPattern     = regexp.MustCompile(`^#{1,6}\s+(.*)$`)
	markdownBulletPattern      = regexp.MustCompile(`^[-*]\s+(.*)$`)
	markdownOrderedPattern     = regexp.MustCompile(`^[0-9]+[.)]\s`)
	markdownLinkPattern        = regexp.MustCompile(`^\[([^\]]*)\]\(([^)\s]+)\)`)
	markdownCustomEmojiPattern = regexp.MustCompile(`^<a?:([a-zA-Z0-9_~]+):([0-9]+)>`)
)

var (
	markdownBoldStyle          = widget.RichTextStyle{Inline: true, TextStyle: fyne.TextStyle{Bold: true}}
	markdownItalicStyle        = widget.RichTextStyle{Inline: true, TextStyle: fyne.TextStyle{Italic: true}}
	markdownUnderlineStyle     = widget.RichTextStyle{Inline: true, TextStyle: fyne.TextStyle{Underline: true}}
	markdownStrikethroughStyle = widget.RichTextStyle{Inline: true, TextStyle: fyne.TextStyle{Strikethrough: true}}
)
