package main

import (
	"regexp"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// markdownWidgets renders Discord markdown content into widgets.
//
// The supported subset is: **bold**, *italic*, __underline__,
// ~~strikethrough~~, `inline code`, ``` fenced code blocks, ||spoiler||,
// [text](url) links (rendered as text), > blockquotes, - and * bullet
// lists, 1. ordered lists, # through ###### headings, <@id> and <#id>
// mentions, and <:name:id> custom emoji. Anything else degrades to
// literal text.
func markdownWidgets(content string) []fyne.CanvasObject {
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
			widgets = append(widgets, headingWidget(headingText))
			lineIndex++

		case strings.HasPrefix(trimmedLine, ">"):
			quoteWidgets, nextIndex := blockQuoteWidgets(lines, lineIndex)
			widgets = append(widgets, quoteWidgets...)
			lineIndex = nextIndex

		case markdownBulletPattern.MatchString(trimmedLine):
			itemText := markdownBulletPattern.ReplaceAllString(trimmedLine, "$1")
			widgets = append(widgets, inlineTextWidget("• "+itemText))
			lineIndex++

		case markdownOrderedPattern.MatchString(trimmedLine):
			widgets = append(widgets, inlineTextWidget(trimmedLine))
			lineIndex++

		default:
			widgets = append(widgets, inlineTextWidget(line))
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

	return label, lineIndex
}

// headingWidget renders a heading line as bold, enlarged text.
func headingWidget(text string) fyne.CanvasObject {
	richText := widget.NewRichText(&widget.TextSegment{
		Text: text,
		Style: widget.RichTextStyle{
			TextStyle: fyne.TextStyle{Bold: true},
			SizeName:  theme.SizeNameHeadingText,
		},
	})
	richText.Wrapping = fyne.TextWrapWord

	return richText
}

// blockQuoteWidgets renders consecutive ">" lines starting at startIndex as
// dimmed text and returns the widgets plus the index of the first line
// after the quote.
func blockQuoteWidgets(lines []string, startIndex int) ([]fyne.CanvasObject, int) {
	var widgets []fyne.CanvasObject

	lineIndex := startIndex
	for ; lineIndex < len(lines); lineIndex++ {
		trimmedLine := strings.TrimSpace(lines[lineIndex])
		if !strings.HasPrefix(trimmedLine, ">") {
			break
		}

		quoteText := strings.TrimPrefix(trimmedLine, ">")
		quoteText = strings.TrimPrefix(quoteText, " ")

		richText := widget.NewRichText(inlineSegments(quoteText)...)
		for _, segment := range richText.Segments {
			textSegment, ok := segment.(*widget.TextSegment)
			if !ok {
				continue
			}

			textSegment.Style.ColorName = theme.ColorNamePlaceHolder
		}

		richText.Wrapping = fyne.TextWrapWord
		widgets = append(widgets, richText)
	}

	return widgets, lineIndex
}

// inlineTextWidget renders a single line of text with inline Discord
// markdown applied as styled RichText segments.
func inlineTextWidget(text string) fyne.CanvasObject {
	richText := widget.NewRichText(inlineSegments(text)...)
	richText.Wrapping = fyne.TextWrapWord

	return richText
}

// inlineSegments parses Discord inline markdown from text into RichText
// segments. Unrecognized or unclosed syntax degrades to literal text.
func inlineSegments(text string) []widget.RichTextSegment {
	var segments []widget.RichTextSegment
	plainText := strings.Builder{}

	flushPlainText := func() {
		if plainText.Len() == 0 {
			return
		}

		segments = append(segments, &widget.TextSegment{Text: plainText.String()})
		plainText.Reset()
	}

	for len(text) > 0 {
		if text[0] == '\\' && len(text) > 1 && isMarkdownPunctuation(text[1]) {
			plainText.WriteByte(text[1])
			text = text[2:]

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

		if segment, length, found := spoilerSegment(text); found {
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

		if segment, length, found := mentionSegment(text); found {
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
	return styledSpan(text, "`", widget.RichTextStyle{TextStyle: fyne.TextStyle{Monospace: true}})
}

// spoilerSegment matches ||content|| at the start of text and returns a
// dimmed segment.
func spoilerSegment(text string) (*widget.TextSegment, int, bool) {
	return styledSpan(text, "||", widget.RichTextStyle{ColorName: theme.ColorNameDisabled})
}

// linkSegment matches [text](url) at the start of text and returns a
// hyperlink-styled segment showing only the link text.
func linkSegment(text string) (*widget.TextSegment, int, bool) {
	match := markdownLinkPattern.FindStringSubmatchIndex(text)
	if match == nil || match[0] != 0 {
		return nil, 0, false
	}

	linkText := text[match[2]:match[3]]
	if linkText == "" {
		linkText = text[match[4]:match[5]]
	}

	return &widget.TextSegment{
		Text:  linkText,
		Style: widget.RichTextStyle{ColorName: theme.ColorNameHyperlink, TextStyle: fyne.TextStyle{Underline: true}},
	}, match[1], true
}

// mentionSegment matches user, channel, and custom emoji mentions at the
// start of text and returns placeholder segments (@user, #channel, :name:).
func mentionSegment(text string) (*widget.TextSegment, int, bool) {
	if match := markdownUserMentionPattern.FindStringSubmatchIndex(text); match != nil && match[0] == 0 {
		return &widget.TextSegment{Text: "@user"}, match[1], true
	}

	if match := markdownChannelMentionPattern.FindStringSubmatchIndex(text); match != nil && match[0] == 0 {
		return &widget.TextSegment{Text: "#channel"}, match[1], true
	}

	if match := markdownCustomEmojiPattern.FindStringSubmatch(text); match != nil {
		return &widget.TextSegment{Text: ":" + match[1] + ":"}, len(match[0]), true
	}

	return nil, 0, false
}

// isMarkdownPunctuation reports whether the byte can be escaped with a
// backslash in Discord markdown.
func isMarkdownPunctuation(character byte) bool {
	return strings.ContainsRune(`\*_~<>|`+"`", rune(character))
}

var (
	markdownHeadingPattern        = regexp.MustCompile(`^#{1,6}\s+(.*)$`)
	markdownBulletPattern         = regexp.MustCompile(`^[-*]\s+(.*)$`)
	markdownOrderedPattern        = regexp.MustCompile(`^[0-9]+[.)]\s`)
	markdownLinkPattern           = regexp.MustCompile(`^\[([^\]]*)\]\(([^)\s]+)\)`)
	markdownUserMentionPattern    = regexp.MustCompile(`^<@!?[0-9]+>`)
	markdownChannelMentionPattern = regexp.MustCompile(`^<#[0-9]+>`)
	markdownCustomEmojiPattern    = regexp.MustCompile(`^<a?:([a-zA-Z0-9_]+):[0-9]+>`)
)

var (
	markdownBoldStyle          = widget.RichTextStyle{TextStyle: fyne.TextStyle{Bold: true}}
	markdownItalicStyle        = widget.RichTextStyle{TextStyle: fyne.TextStyle{Italic: true}}
	markdownUnderlineStyle     = widget.RichTextStyle{TextStyle: fyne.TextStyle{Underline: true}}
	markdownStrikethroughStyle = widget.RichTextStyle{TextStyle: fyne.TextStyle{Strikethrough: true}}
)
