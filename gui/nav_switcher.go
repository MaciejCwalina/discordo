package main

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/discord"
)

// navCandidate is one channel or DM the quick switcher can open.
type navCandidate struct {
	entry sidebarEntry

	// label is the channel part, e.g. "#general" or "@ana".
	label string

	// server is the guild name; empty for DMs.
	server string

	// recency ranks recently used buffers first for an empty query:
	// higher is more recent, 0 means not open in a tab.
	recency uint64
}

// searchText is what queries are matched against, so a query can name
// the server as well as the channel.
func (candidate navCandidate) searchText() string {
	if candidate.server == "" {
		return candidate.label
	}

	return candidate.label + " — " + candidate.server
}

// navSwitcherCandidates lists every channel and DM across all servers:
// DMs first, then servers in rail order. Must run on the UI thread.
func (ui *chatUI) navSwitcherCandidates() []navCandidate {
	recency := map[discord.ChannelID]uint64{}
	for _, tab := range ui.navigation().tabs.tabs {
		recency[tab.entry.channelID] = tab.lastUsed
	}

	candidates := []navCandidate{}
	appendEntries := func(entries []sidebarEntry, server string) {
		for _, entry := range entries {
			if entry.category {
				continue
			}

			candidates = append(candidates, navCandidate{
				entry:   entry,
				label:   navChannelLabel(entry),
				server:  server,
				recency: recency[entry.channelID],
			})
		}
	}

	appendEntries(ui.sidebarChannels[0], "")
	for _, rail := range ui.railEntries {
		if !rail.IsDM {
			appendEntries(ui.sidebarChannels[rail.GuildID], rail.Name)
		}
	}

	return candidates
}

// navRankCandidates filters and orders candidates for a query. An empty
// query lists recently used buffers first, then everything in its
// original order; otherwise the best matches come first, ties keeping
// their original order.
func navRankCandidates(query string, candidates []navCandidate) []navCandidate {
	type scored struct {
		candidate navCandidate
		score     int
	}

	ranked := []scored{}
	for _, candidate := range candidates {
		score := navFuzzyScore(query, candidate.searchText())
		if score >= 0 {
			ranked = append(ranked, scored{candidate: candidate, score: score})
		}
	}

	slices.SortStableFunc(ranked, func(a, b scored) int {
		if strings.TrimSpace(query) == "" {
			return cmp.Compare(b.candidate.recency, a.candidate.recency)
		}

		return cmp.Compare(b.score, a.score)
	})

	results := make([]navCandidate, len(ranked))
	for index, item := range ranked {
		results[index] = item.candidate
	}

	return results
}

// navFuzzyScore rates how well a query matches text, or returns -1 for no
// match. Each whitespace-separated query word must match on its own, so
// "gen goph" finds "#general — Gophers". A contiguous substring beats a
// scattered subsequence; earlier matches, word-start matches and shorter
// texts score higher.
func navFuzzyScore(query, text string) int {
	words := strings.Fields(strings.ToLower(query))
	lowerText := strings.ToLower(text)
	if len(words) == 0 {
		return 0
	}

	total := 0
	for _, word := range words {
		score := navWordScore(word, lowerText)
		if score < 0 {
			return -1
		}

		total += score
	}

	// Prefer the shorter of two otherwise equal matches: "#go" over
	// "#go-dev" for the query "go".
	return max(total-len([]rune(lowerText)), 0)
}

// navWordScore rates one lowercase query word against lowercase text, or
// returns -1 when its letters do not appear in order.
func navWordScore(word, text string) int {
	const (
		substringBase    = 1000
		subsequenceBase  = 400
		wordStartBonus   = 200
		positionPenalty  = 5
		gapPenalty       = 3
		minimumSubstring = subsequenceBase + 1
	)

	runes := []rune(text)

	if byteIndex := strings.Index(text, word); byteIndex >= 0 {
		position := len([]rune(text[:byteIndex]))
		score := substringBase - position*positionPenalty
		if navIsWordStart(runes, position) {
			score += wordStartBonus
		}

		return max(score, minimumSubstring)
	}

	score := subsequenceBase
	wordRunes := []rune(word)
	matched := 0
	lastMatch := -1
	for position, letter := range runes {
		if matched == len(wordRunes) {
			break
		}

		if letter != wordRunes[matched] {
			continue
		}

		if lastMatch >= 0 {
			score -= (position - lastMatch - 1) * gapPenalty
		}

		if navIsWordStart(runes, position) {
			score += wordStartBonus / 10
		}

		lastMatch = position
		matched++
	}

	if matched < len(wordRunes) {
		return -1
	}

	return min(max(score, 1), subsequenceBase)
}

// navIsWordStart reports whether position begins a word: the text start
// or right after a non-alphanumeric rune such as '#', '-' or a space.
func navIsWordStart(runes []rune, position int) bool {
	if position == 0 {
		return true
	}

	previous := runes[position-1]

	return !unicode.IsLetter(previous) && !unicode.IsDigit(previous)
}

// showQuickSwitcher opens the Ctrl+K channel switcher. Must run on the UI
// thread.
func (ui *chatUI) showQuickSwitcher() {
	nav := ui.navigation()
	if nav.switcherOpen {
		return
	}

	all := ui.navSwitcherCandidates()
	results := navRankCandidates("", all)
	highlighted := 0

	// Arrow keys move the list selection programmatically; only a click
	// (no key in flight) should open the channel.
	movingByKey := false

	var popup *widget.PopUp
	closeSwitcher := func() {
		nav.switcherOpen = false
		popup.Hide()
		ui.window.Canvas().Focus(ui.composerEntry)
	}

	open := func(index int) {
		if index < 0 || index >= len(results) {
			return
		}

		entry := results[index].entry
		closeSwitcher()
		ui.jumpToChannel(entry)
	}

	resultList := widget.NewList(
		func() int { return len(results) },
		func() fyne.CanvasObject {
			row := widget.NewRichText(
				navInlineSegment("", theme.ColorNameForeground, false),
				navInlineSegment("", theme.ColorNamePlaceHolder, false),
			)
			row.Truncation = fyne.TextTruncateEllipsis

			return row
		},
		func(id widget.ListItemID, item fyne.CanvasObject) {
			row, ok := item.(*widget.RichText)
			if !ok || int(id) >= len(results) || len(row.Segments) < 2 {
				return
			}

			candidate := results[id]
			row.Segments[0].(*widget.TextSegment).Text = candidate.label
			row.Segments[1].(*widget.TextSegment).Text = ""
			if candidate.server != "" {
				row.Segments[1].(*widget.TextSegment).Text = " — " + candidate.server
			}

			row.Refresh()
		},
	)

	resultList.OnSelected = func(id widget.ListItemID) {
		highlighted = int(id)
		if !movingByKey {
			open(highlighted)
		}
	}

	moveHighlight := func(index int) {
		if len(results) == 0 {
			return
		}

		highlighted = min(max(index, 0), len(results)-1)
		movingByKey = true
		resultList.Select(highlighted)
		resultList.ScrollTo(highlighted)
		movingByKey = false
	}

	search := &navSwitcherEntry{
		onUp:     func() { moveHighlight(highlighted - 1) },
		onDown:   func() { moveHighlight(highlighted + 1) },
		onEnter:  func() { open(highlighted) },
		onEscape: closeSwitcher,
	}
	search.ExtendBaseWidget(search)
	search.SetPlaceHolder("jump to channel or DM…")
	search.OnChanged = func(query string) {
		results = navRankCandidates(query, all)
		resultList.UnselectAll()
		resultList.Refresh()
		moveHighlight(0)
	}

	hint := columnText("↑↓ move · Enter open · Esc close", theme.ColorNamePlaceHolder, fyne.TextAlignTrailing)
	content := container.NewBorder(search, hint, nil, nil, resultList)

	popup = widget.NewModalPopUp(content, ui.window.Canvas())
	popup.Resize(fyne.NewSize(560, 400))
	nav.switcherOpen = true
	popup.Show()
	moveHighlight(0)
	ui.window.Canvas().Focus(search)
}

// navSwitcherEntry is the quick switcher's search line; it steers the
// result list with the arrow keys instead of moving the text cursor.
type navSwitcherEntry struct {
	widget.Entry

	onUp, onDown, onEnter, onEscape func()
}

// TypedKey routes navigation keys to the switcher and the rest to the
// Entry.
func (entry *navSwitcherEntry) TypedKey(event *fyne.KeyEvent) {
	handlers := map[fyne.KeyName]func(){
		fyne.KeyUp:     entry.onUp,
		fyne.KeyDown:   entry.onDown,
		fyne.KeyReturn: entry.onEnter,
		fyne.KeyEnter:  entry.onEnter,
		fyne.KeyEscape: entry.onEscape,
	}

	if handler := handlers[event.Name]; handler != nil {
		handler()

		return
	}

	entry.Entry.TypedKey(event)
}
