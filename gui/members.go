package main

import (
	"fmt"
	"log"
	"slices"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/ayn2op/arikawa/v3/discord"
	"github.com/ayn2op/arikawa/v3/state"
)

// memberListWidth pins the panel width to the design mockup's right column.
const memberListWidth = 200

// memberAvatarSize is the diameter of the round avatar in a member row.
const memberAvatarSize = 28

// memberStatusDotSize is the diameter of the green online indicator dot.
const memberStatusDotSize = 10

// memberList is the Discord-style right-hand panel listing the members of
// the currently selected guild, with an "Online — N" header and one row per
// member. Rows are rebuilt from the arikawa state cache on Refresh.
type memberList struct {
	widget.BaseWidget

	discordState *state.State
	guildID      discord.GuildID

	header *widget.RichText
	rows   *fyne.Container
}

// newMemberList builds an empty member panel bound to the client state.
// Call SetGuild to point it at a guild; a zero guild ID leaves it hidden.
func newMemberList(discordState *state.State) *memberList {
	list := &memberList{
		BaseWidget:   widget.BaseWidget{},
		discordState: discordState,
		header:       newMutedLabel(),
		rows:         container.NewVBox(),
	}
	list.ExtendBaseWidget(list)

	return list
}

// SetGuild points the panel at a guild. A zero guild ID means DM context:
// the panel hides itself and shows nothing until a guild is set again.
func (list *memberList) SetGuild(guildID discord.GuildID) {
	list.guildID = guildID

	if !guildID.IsValid() {
		fyne.Do(func() {
			list.Hide()
			list.clearContent()
		})

		return
	}

	fyne.Do(list.Show)

	list.Refresh()
}

// Refresh re-reads the guild's members from the state cache and rebuilds
// the rows. The cache read may fall back to a REST fetch, so it runs off
// the UI thread; stale results from a superseded guild are discarded.
func (list *memberList) Refresh() {
	guildID := list.guildID
	if !guildID.IsValid() {
		fyne.Do(list.clearContent)

		return
	}

	go func() {
		members, err := list.discordState.Members(guildID)
		if err != nil {
			log.Printf("member list load failed for %v: %v", guildID, err)

			return
		}

		slices.SortStableFunc(members, func(left, right discord.Member) int {
			return strings.Compare(left.User.Username, right.User.Username)
		})

		onlineCount := 0
		rows := make([]fyne.CanvasObject, 0, len(members))

		for _, member := range members {
			online := memberIsOnline(list.discordState, guildID, member)
			if online {
				onlineCount++
			}

			rows = append(rows, memberRow(member, online))
		}

		fyne.Do(func() {
			if list.guildID != guildID {
				return
			}

			setMutedLabelText(list.header, fmt.Sprintf("Online — %d", onlineCount), true)
			list.rows.Objects = rows
			list.rows.Refresh()
		})
	}()
}

// clearContent empties the panel; must run on the UI thread.
func (list *memberList) clearContent() {
	setMutedLabelText(list.header, "", true)
	list.rows.Objects = nil
	list.rows.Refresh()
}

// MinSize reports the fixed panel width with the content's height.
func (list *memberList) MinSize() fyne.Size {
	size := list.BaseWidget.MinSize()

	return fyne.NewSize(memberListWidth, size.Height)
}

// CreateRenderer renders the header above a scrolling stack of member rows.
func (list *memberList) CreateRenderer() fyne.WidgetRenderer {
	panel := container.NewVScroll(container.NewVBox(list.header, list.rows))

	return widget.NewSimpleRenderer(panel)
}

// memberIsOnline reports whether the member's cached presence marks them
// online. Presence lookups hit the local cache only, never the network.
func memberIsOnline(discordState *state.State, guildID discord.GuildID, member discord.Member) bool {
	presence, err := discordState.Presence(guildID, member.User.ID)
	if err != nil || presence == nil {
		return false
	}

	return presence.Status == discord.OnlineStatus
}

// memberRow renders one member line: avatar (with a green dot when online)
// followed by the display name in muted text.
func memberRow(member discord.Member, online bool) fyne.CanvasObject {
	name := member.User.Username
	if member.Nick != "" {
		name = member.Nick
	}

	nameLabel := newMutedLabel()
	setMutedLabelText(nameLabel, name, false)

	return container.NewBorder(nil, nil, memberAvatarBlock(member, online), nil, nameLabel)
}

// memberAvatarBlock renders the member's avatar, optionally with the green
// online dot overlaid at its bottom-right corner.
func memberAvatarBlock(member discord.Member, online bool) fyne.CanvasObject {
	avatarURL := memberAvatarURL(member)

	var avatar fyne.CanvasObject
	if avatarURL != "" {
		avatar = newFixedSizeBox(imageWidgetFor(avatarURL), fyne.NewSize(memberAvatarSize, memberAvatarSize))
	} else {
		avatar = canvas.NewCircle(theme.Color(theme.ColorNameInputBackground))
	}

	if !online {
		return avatar
	}

	dot := canvas.NewCircle(theme.Color(theme.ColorNameSuccess))

	return container.New(avatarDotLayout{}, avatar, dot)
}

// memberAvatarURL builds the CDN URL for the member's global avatar, or
// returns an empty string when the user has no avatar hash.
func memberAvatarURL(member discord.Member) string {
	hash := member.User.Avatar
	if hash == "" {
		return ""
	}

	return fmt.Sprintf("https://cdn.discordapp.com/avatars/%s/%s.png", member.User.ID, hash)
}

// avatarDotLayout places the first object at full size and pins the second
// (the status dot) to its bottom-right corner.
type avatarDotLayout struct{}

// Layout positions the avatar across the whole area and the dot in its
// bottom-right corner.
func (avatarDotLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	if len(objects) == 0 {
		return
	}

	objects[0].Move(fyne.NewPos(0, 0))
	objects[0].Resize(size)

	if len(objects) < 2 {
		return
	}

	objects[1].Move(fyne.NewPos(size.Width-memberStatusDotSize, size.Height-memberStatusDotSize))
	objects[1].Resize(fyne.NewSize(memberStatusDotSize, memberStatusDotSize))
}

// MinSize reports the largest child's minimum size.
func (avatarDotLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	size := fyne.NewSize(0, 0)

	for _, object := range objects {
		minSize := object.MinSize()
		if minSize.Width > size.Width {
			size.Width = minSize.Width
		}

		if minSize.Height > size.Height {
			size.Height = minSize.Height
		}
	}

	return size
}

// fixedSizeBox pins inner to a fixed size regardless of its own MinSize.
type fixedSizeBox struct {
	widget.BaseWidget

	inner fyne.CanvasObject
	size  fyne.Size
}

// newFixedSizeBox wraps inner so it always occupies size.
func newFixedSizeBox(inner fyne.CanvasObject, size fyne.Size) *fixedSizeBox {
	box := &fixedSizeBox{
		BaseWidget: widget.BaseWidget{},
		inner:      inner,
		size:       size,
	}
	box.ExtendBaseWidget(box)

	return box
}

// MinSize reports the pinned size.
func (box *fixedSizeBox) MinSize() fyne.Size {
	return box.size
}

// CreateRenderer lays inner out at the box's allocated size.
func (box *fixedSizeBox) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(box.inner)
}

// newMutedLabel builds a rich-text label styled like the mockup's muted
// member names and category headers.
func newMutedLabel() *widget.RichText {
	label := widget.NewRichText()
	label.Truncation = fyne.TextTruncateEllipsis

	return label
}

// setMutedLabelText replaces the label's single muted segment with text;
// bold marks the category-header style from the design mockup.
func setMutedLabelText(label *widget.RichText, text string, bold bool) {
	label.Segments = []widget.RichTextSegment{
		&widget.TextSegment{
			Text: text,
			Style: widget.RichTextStyle{
				ColorName: theme.ColorNamePlaceHolder,
				TextStyle: fyne.TextStyle{Bold: bold},
			},
		},
	}
	label.Refresh()
}
