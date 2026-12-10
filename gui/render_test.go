package main

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/discord"
)

// fakeMentionResolver answers mentions from fixed maps.
type fakeMentionResolver struct {
	users    map[discord.UserID]string
	channels map[discord.ChannelID]string
	roles    map[discord.RoleID]string
	selfID   discord.UserID
	selfRole discord.RoleID
	everyone bool
}

func (resolver fakeMentionResolver) userMention(userID discord.UserID) (string, bool) {
	name, found := resolver.users[userID]
	if !found {
		name = unknownUserMention
	}

	return name, userID == resolver.selfID
}

func (resolver fakeMentionResolver) channelMention(channelID discord.ChannelID) string {
	if name, found := resolver.channels[channelID]; found {
		return name
	}

	return unknownChannelMention
}

func (resolver fakeMentionResolver) roleMention(roleID discord.RoleID) (string, bool) {
	name, found := resolver.roles[roleID]
	if !found {
		name = unknownRoleMention
	}

	return name, roleID == resolver.selfRole
}

func (resolver fakeMentionResolver) everyoneMention() bool {
	return resolver.everyone
}

func testResolver() fakeMentionResolver {
	return fakeMentionResolver{
		users:    map[discord.UserID]string{1: "alice", 2: "bob"},
		channels: map[discord.ChannelID]string{10: "general"},
		roles:    map[discord.RoleID]string{20: "mods"},
		selfID:   2,
		selfRole: 20,
		everyone: true,
	}
}

func TestParseMention(t *testing.T) {
	cases := []struct {
		text   string
		kind   mentionKind
		id     uint64
		length int
		found  bool
	}{
		{"<@123> hi", mentionUser, 123, 6, true},
		{"<@!123>", mentionUser, 123, 7, true},
		{"<@&45>", mentionRole, 45, 6, true},
		{"<#67>.", mentionChannel, 67, 5, true},
		{"@everyone!", mentionEveryone, 0, 9, true},
		{"@here", mentionEveryone, 0, 5, true},
		{"@hereafter", 0, 0, 0, false},
		{"<t:1700000000:R>", mentionTimestamp, 1700000000, 16, true},
		{"</ping:99>", mentionCommand, 0, 10, true},
		{"<@abc>", 0, 0, 0, false},
		{"plain", 0, 0, 0, false},
	}

	for _, testCase := range cases {
		mention, found := parseMention(testCase.text)
		if found != testCase.found {
			t.Errorf("%q: found = %v, want %v", testCase.text, found, testCase.found)

			continue
		}

		if !found {
			continue
		}

		if mention.kind != testCase.kind || mention.id != testCase.id || mention.length != testCase.length {
			t.Errorf("%q: got kind %d id %d length %d, want %d %d %d", testCase.text, mention.kind, mention.id, mention.length, testCase.kind, testCase.id, testCase.length)
		}
	}
}

func TestMentionDisplay(t *testing.T) {
	resolver := testResolver()
	now := time.Now()

	cases := []struct {
		text     string
		resolver mentionResolver
		want     string
		self     bool
	}{
		{"<@1>", resolver, "@alice", false},
		{"<@!2>", resolver, "@bob", true},
		{"<@3>", resolver, "@unknown-user", false},
		{"<#10>", resolver, "#general", false},
		{"<#11>", resolver, "#unknown", false},
		{"<@&20>", resolver, "@mods", true},
		{"@everyone", resolver, "@everyone", true},
		{"@here", nil, "@here", false},
		{"<@1>", nil, "@unknown-user", false},
		{"</ping:1>", resolver, "/ping", false},
	}

	for _, testCase := range cases {
		mention, found := parseMention(testCase.text)
		if !found {
			t.Fatalf("%q: not parsed", testCase.text)
		}

		got, self := mentionDisplay(mention, testCase.resolver, now)
		if got != testCase.want || self != testCase.self {
			t.Errorf("%q: got %q self=%v, want %q self=%v", testCase.text, got, self, testCase.want, testCase.self)
		}
	}
}

func TestRelativeTime(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		moment time.Time
		want   string
	}{
		{now.Add(-3 * time.Hour), "3 hours ago"},
		{now.Add(time.Minute), "in 1 minute"},
		{now.Add(-48 * time.Hour), "2 days ago"},
		{now, "0 seconds ago"},
	}

	for _, testCase := range cases {
		if got := relativeTime(testCase.moment, now); got != testCase.want {
			t.Errorf("relativeTime(%v) = %q, want %q", testCase.moment, got, testCase.want)
		}
	}
}

func TestBareURLLength(t *testing.T) {
	cases := []struct {
		text string
		want string
	}{
		{"https://example.com/a b", "https://example.com/a"},
		{"http://example.com.", "http://example.com"},
		{"https://example.com/x?y=1, then", "https://example.com/x?y=1"},
		{"https://en.wikipedia.org/wiki/Go_(language) yes", "https://en.wikipedia.org/wiki/Go_(language)"},
		{"https://example.com)", "https://example.com"},
		{"HTTPS://EXAMPLE.COM", "HTTPS://EXAMPLE.COM"},
		{"https://", ""},
		{"ftp://example.com", ""},
		{"example.com", ""},
	}

	for _, testCase := range cases {
		if got := testCase.text[:bareURLLength(testCase.text)]; got != testCase.want {
			t.Errorf("bareURLLength(%q) gives %q, want %q", testCase.text, got, testCase.want)
		}
	}
}

func TestHyperlinkSegmentFor(t *testing.T) {
	if hyperlinkSegmentFor("x", "javascript:alert(1)") != nil {
		t.Error("non-http scheme must not become a link")
	}

	if hyperlinkSegmentFor("x", "/relative") != nil {
		t.Error("relative URL must not become a link")
	}

	link := hyperlinkSegmentFor("docs", "https://example.com/docs")
	if link == nil || link.Text != "docs" || link.URL.Host != "example.com" {
		t.Errorf("unexpected link %+v", link)
	}
}

func TestInlineSegmentsLinksMentionsAndEmoji(t *testing.T) {
	renderer := &markdownRenderer{resolver: testResolver(), spoilers: &spoilerGroup{}}

	segments := renderer.inlineSegments("hi <@2>, see [docs](https://example.com) or https://go.dev. <:wave:123> mail me@here.com")

	var links, emoji int
	var selfMention *widget.TextSegment
	plain := ""

	for _, segment := range segments {
		switch typed := segment.(type) {
		case *widget.HyperlinkSegment:
			links++
		case *emojiSegment:
			emoji++
			if typed.url != "https://cdn.discordapp.com/emojis/123.png?size=48" {
				t.Errorf("emoji url = %q", typed.url)
			}
		case *widget.TextSegment:
			if typed.Text == "@bob" {
				selfMention = typed
			}

			plain += typed.Text
		}
	}

	if links != 2 {
		t.Errorf("links = %d, want 2", links)
	}

	if emoji != 1 {
		t.Errorf("emoji = %d, want 1", emoji)
	}

	if selfMention == nil || selfMention.Style.ColorName != theme.ColorNamePrimary || !selfMention.Style.TextStyle.Bold {
		t.Errorf("self mention not highlighted: %+v", selfMention)
	}

	if want := "hi @bob, see  or . "; len(plain) < len(want) || plain[:len(want)] != want {
		t.Errorf("plain text = %q", plain)
	}

	if plain[len(plain)-len("mail me@here.com"):] != "mail me@here.com" {
		t.Errorf("email treated as mention: %q", plain)
	}
}

func TestSpoilerToggle(t *testing.T) {
	if got := spoilerMask("ab c"); got != "██ █" {
		t.Errorf("spoilerMask = %q", got)
	}

	renderer := &markdownRenderer{spoilers: &spoilerGroup{}}

	widgets := renderer.widgets("the ||secret|| is out")
	if len(widgets) != 1 {
		t.Fatalf("widgets = %d, want 1", len(widgets))
	}

	line, ok := widgets[0].(*spoilerLine)
	if !ok {
		t.Fatalf("spoiler line not wrapped: %T", widgets[0])
	}

	if got := line.richText.String(); got != "the ██████ is out" {
		t.Errorf("hidden text = %q", got)
	}

	renderer.spoilers.toggle()

	if got := line.richText.String(); got != "the secret is out" {
		t.Errorf("revealed text = %q", got)
	}

	renderer.spoilers.toggle()

	if got := line.richText.String(); got != "the ██████ is out" {
		t.Errorf("re-hidden text = %q", got)
	}
}

func TestImageCacheKey(t *testing.T) {
	first := imageCacheKey("https://cdn.discordapp.com/attachments/1/2/a.png?ex=1&is=2&hm=3")
	second := imageCacheKey("https://cdn.discordapp.com/attachments/1/2/a.png?ex=9&is=8&hm=7")
	other := imageCacheKey("https://cdn.discordapp.com/attachments/1/2/b.png?ex=1")

	if first != second {
		t.Error("query string must not affect the cache key")
	}

	if first == other {
		t.Error("different paths must have different keys")
	}

	if len(first) != 64 {
		t.Errorf("key length = %d, want 64 hex chars", len(first))
	}
}

func TestImageCacheEvictions(t *testing.T) {
	base := time.Now()
	files := []cachedImageFile{
		{name: "new", size: 40, modified: base},
		{name: "old", size: 40, modified: base.Add(-2 * time.Hour)},
		{name: "mid", size: 40, modified: base.Add(-time.Hour)},
	}

	if evicted := imageCacheEvictions(files, 120, 60); len(evicted) != 0 {
		t.Errorf("within limit evicted %v", evicted)
	}

	evicted := imageCacheEvictions(files, 100, 60)
	if len(evicted) != 2 || evicted[0] != "old" || evicted[1] != "mid" {
		t.Errorf("evicted = %v, want [old mid]", evicted)
	}
}

func TestHumanSize(t *testing.T) {
	cases := map[uint64]string{
		0:               "0 B",
		512:             "512 B",
		1024:            "1.0 KB",
		1536:            "1.5 KB",
		5 * 1024 * 1024: "5.0 MB",
		3 << 30:         "3.0 GB",
	}

	for size, want := range cases {
		if got := humanSize(size); got != want {
			t.Errorf("humanSize(%d) = %q, want %q", size, got, want)
		}
	}
}

func TestFormatDuration(t *testing.T) {
	if got := formatDuration(12.4); got != "0:12" {
		t.Errorf("formatDuration(12.4) = %q", got)
	}

	if got := formatDuration(125.6); got != "2:06" {
		t.Errorf("formatDuration(125.6) = %q", got)
	}
}

func TestIsImageAttachment(t *testing.T) {
	cases := []struct {
		attachment discord.Attachment
		want       bool
	}{
		{discord.Attachment{ContentType: "image/png", Filename: "a.png"}, true},
		{discord.Attachment{ContentType: "video/mp4", Filename: "a.mp4"}, false},
		{discord.Attachment{ContentType: "audio/ogg", Filename: "voice-message.ogg"}, false},
		{discord.Attachment{Filename: "PHOTO.JPG"}, true},
		{discord.Attachment{Filename: "notes.txt"}, false},
	}

	for _, testCase := range cases {
		if got := isImageAttachment(testCase.attachment); got != testCase.want {
			t.Errorf("isImageAttachment(%+v) = %v, want %v", testCase.attachment, got, testCase.want)
		}
	}
}

func TestBufferFontFor(t *testing.T) {
	cases := []struct {
		style fyne.TextStyle
		want  fyne.Resource
	}{
		{fyne.TextStyle{}, bufferFontRegular},
		{fyne.TextStyle{Monospace: true}, bufferFontRegular},
		{fyne.TextStyle{Bold: true}, bufferFontBold},
		{fyne.TextStyle{Italic: true, Monospace: true}, bufferFontItalic},
		{fyne.TextStyle{Bold: true, Italic: true}, bufferFontBoldItalic},
	}

	for _, testCase := range cases {
		if got := bufferFontFor(testCase.style); got != testCase.want {
			t.Errorf("bufferFontFor(%+v) = %s, want %s", testCase.style, got.Name(), testCase.want.Name())
		}
	}

	if len(bufferFontRegular.Content()) == 0 {
		t.Error("embedded regular font is empty")
	}
}
