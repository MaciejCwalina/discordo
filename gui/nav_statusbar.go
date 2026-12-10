package main

import (
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// navConnectionState is the gateway health shown in the status bar.
type navConnectionState int

const (
	// navConnecting is the state before the first health check.
	navConnecting navConnectionState = iota
	navConnected
	navReconnecting
	navDisconnected
)

// navLatencyPollInterval is how often the status bar samples gateway
// health and heartbeat latency. Discord heartbeats every ~40 s, so
// polling faster would only re-read the same value.
const navLatencyPollInterval = 5 * time.Second

// newNavStatusBar builds the slim bottom status bar.
func (ui *chatUI) newNavStatusBar() fyne.CanvasObject {
	nav := ui.navigation()
	nav.statusLeft = widget.NewRichText()
	nav.statusLeft.Truncation = fyne.TextTruncateEllipsis
	nav.statusRight = widget.NewRichText()
	nav.statusRight.Truncation = fyne.TextTruncateOff

	background := canvas.NewRectangle(theme.Color(theme.ColorNameHeaderBackground))
	separator := canvas.NewRectangle(theme.Color(theme.ColorNameSeparator))
	separator.SetMinSize(fyne.NewSize(1, 1))

	ui.refreshNavStatus()

	row := container.NewBorder(nil, nil, nil, nav.statusRight, nav.statusLeft)

	return container.NewStack(background, container.NewBorder(separator, nil, nil, nil, row))
}

// startNavStatus loads the username and keeps the clock and gateway
// latency current until ui.stop closes. Call it from start().
func (ui *chatUI) startNavStatus() {
	go ui.navStatusLoop()
}

// navStatusLoop ticks the clock on minute boundaries and samples the
// gateway between them. Runs on its own goroutine.
func (ui *chatUI) navStatusLoop() {
	if me, err := ui.state.Me(); err == nil {
		username := me.Username
		fyne.Do(func() {
			ui.navigation().username = username
			ui.refreshNavStatus()
		})
	}

	ui.sampleGateway()

	pollTicker := time.NewTicker(navLatencyPollInterval)
	defer pollTicker.Stop()

	// Fire on the next minute boundary so the clock flips on time rather
	// than up to a minute late.
	clockTimer := time.NewTimer(time.Until(time.Now().Truncate(time.Minute).Add(time.Minute)))
	defer clockTimer.Stop()

	for {
		select {
		case <-ui.stop:
			return
		case <-pollTicker.C:
			ui.sampleGateway()
		case <-clockTimer.C:
			clockTimer.Reset(time.Until(time.Now().Truncate(time.Minute).Add(time.Minute)))
			fyne.Do(ui.refreshNavStatus)
		}
	}
}

// sampleGateway reads gateway liveness and heartbeat latency. A dead
// gateway shows as disconnected unless the reconnect watchdog already
// reported a reconnect attempt; a live one always shows as connected.
// Runs off the UI thread.
func (ui *chatUI) sampleGateway() {
	if ui.session == nil {
		return
	}

	alive := ui.session.GatewayIsAlive()

	var latency time.Duration
	hasLatency := false
	if gateway := ui.session.Gateway(); alive && gateway != nil {
		latency = gateway.Latency()
		// Between sending a heartbeat and its ack, the echo is older than
		// the send and the difference is negative; keep the last value.
		hasLatency = latency > 0
	}

	fyne.Do(func() {
		nav := ui.navigation()
		if hasLatency {
			nav.latency = latency
			nav.hasLatency = true
		}

		switch {
		case alive:
			nav.connection = navConnected
		case nav.connection != navReconnecting:
			nav.connection = navDisconnected
		}

		ui.refreshNavStatus()
	})
}

// setConnectionState updates the gateway indicator from any goroutine.
func (ui *chatUI) setConnectionState(state navConnectionState) {
	fyne.Do(func() {
		ui.navigation().connection = state
		ui.refreshNavStatus()
	})
}

// noteReconnectStatus maps the reconnect watchdog's status text onto the
// gateway indicator, so the watchdog needs no changes: an empty status
// means it recovered, anything else means it is retrying. Safe from any
// goroutine.
func (ui *chatUI) noteReconnectStatus(text string) {
	if text == "" {
		ui.setConnectionState(navConnected)

		return
	}

	if strings.HasPrefix(text, "reconnecting") {
		ui.setConnectionState(navReconnecting)
	}
}

// refreshNavStatus redraws the status bar from current state. Must run on
// the UI thread.
func (ui *chatUI) refreshNavStatus() {
	nav := ui.navigation()
	if nav.statusLeft == nil || nav.statusRight == nil {
		return
	}

	currentNumber := nav.tabs.numberOf(ui.selectedChannelID)
	currentLabel := ""
	if currentNumber > 0 {
		entry, _ := nav.tabs.at(currentNumber)
		currentLabel = navBufferLabel(currentNumber, navChannelLabel(entry), ui.serverName(entry.guildID))
	}

	var mentionTabs, unreadTabs []int
	for index, tab := range nav.tabs.tabs {
		if tab.entry.channelID == ui.selectedChannelID {
			continue
		}

		activity := nav.activityFor(tab.entry)
		if activity.mentions > 0 {
			mentionTabs = append(mentionTabs, index+1)
		} else if activity.hasActivity() {
			unreadTabs = append(unreadTabs, index+1)
		}
	}

	nav.statusLeft.Segments = navStatusLeftSegments(time.Now(), nav.username, currentLabel, mentionTabs, unreadTabs)
	nav.statusLeft.Refresh()

	nav.statusRight.Segments = []widget.RichTextSegment{
		navStatusSegment("● ", navConnectionColor(nav.connection)),
		navStatusSegment(navConnectionText(nav.connection, nav.latency, nav.hasLatency), theme.ColorNamePlaceHolder),
	}
	nav.statusRight.Refresh()
}

// navStatusLeftSegments lays out "[11:07] [maciej] [2:Gophers/#go-dev]
// [act: 3,5]": mention tabs come first in amber, plain unread tabs after.
// Empty parts are left out.
func navStatusLeftSegments(now time.Time, username, bufferLabel string, mentionTabs, unreadTabs []int) []widget.RichTextSegment {
	dim := theme.ColorNamePlaceHolder
	segments := []widget.RichTextSegment{navStatusSegment(navClockText(now), dim)}

	if username != "" {
		segments = append(segments,
			navStatusSegment("  [", dim),
			navStatusSegment(username, theme.ColorNameHyperlink),
			navStatusSegment("]", dim),
		)
	}

	if bufferLabel != "" {
		segments = append(segments, navStatusSegment("  "+bufferLabel, dim))
	}

	if len(mentionTabs)+len(unreadTabs) > 0 {
		segments = append(segments, navStatusSegment("  [act: ", dim))
		separator := ""
		for _, number := range mentionTabs {
			segments = append(segments, navStatusSegment(separator+strconv.Itoa(number), theme.ColorNamePrimary))
			separator = ","
		}

		for _, number := range unreadTabs {
			segments = append(segments, navStatusSegment(separator+strconv.Itoa(number), theme.ColorNameForeground))
			separator = ","
		}

		segments = append(segments, navStatusSegment("]", dim))
	}

	return segments
}

// navClockText renders the clock part, e.g. "[11:07]".
func navClockText(now time.Time) string {
	return "[" + now.Format("15:04") + "]"
}

// navBufferLabel renders the current buffer, e.g. "[2:Gophers/#go-dev]",
// or "[4:@ana]" for a DM.
func navBufferLabel(number int, channel, server string) string {
	label := strconv.Itoa(number) + ":"
	if server != "" {
		label += server + "/"
	}

	return "[" + label + channel + "]"
}

// navConnectionText renders the gateway indicator text after the dot.
func navConnectionText(state navConnectionState, latency time.Duration, hasLatency bool) string {
	switch state {
	case navConnected:
		if hasLatency {
			return "gateway connected · " + strconv.FormatInt(latency.Milliseconds(), 10) + " ms"
		}

		return "gateway connected"
	case navReconnecting:
		return "gateway reconnecting…"
	case navDisconnected:
		return "gateway disconnected"
	default:
		return "gateway connecting…"
	}
}

// navConnectionColor picks the indicator dot colour: green when
// connected, amber while (re)connecting, red when down.
func navConnectionColor(state navConnectionState) fyne.ThemeColorName {
	switch state {
	case navConnected:
		return theme.ColorNameSuccess
	case navDisconnected:
		return theme.ColorNameError
	default:
		return theme.ColorNameWarning
	}
}

// navStatusSegment is an inline caption-sized text run for the status bar.
func navStatusSegment(text string, colorName fyne.ThemeColorName) *widget.TextSegment {
	style := widget.RichTextStyleInline
	style.ColorName = colorName
	style.SizeName = theme.SizeNameCaptionText

	return &widget.TextSegment{Text: text, Style: style}
}
