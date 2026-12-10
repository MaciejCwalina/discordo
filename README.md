# Discordo GUI

A lightweight graphical Discord client with an IRC/terminal-style look, built with [Fyne](https://fyne.io) on top of [Discordo](https://github.com/ayn2op/discordo)'s protocol stack.

Discordo is a Discord *terminal* client; this fork adds a desktop GUI (`gui/`) that reuses its session handling, TLS-fingerprinted HTTP client and login flows, but draws a dense, monospace, keyboard-friendly window instead of a TUI.

![Preview](.github/gui-preview.png)

## Features

- **Buffer-style layout**: server rail, a folding server/channel tree, numbered channel tabs and a status bar with connection state and latency. Hide all sidebars with Ctrl+B.
- **Messages**: IRC-style aligned lines (time · nick · text) with per-user nick colours, Markdown (bold/italic via bundled JetBrains Mono, code blocks, quotes, spoilers), resolved mentions, clickable links, custom emoji, embeds, reactions, replies, and an "(edited)" marker.
- **Images and files**: thumbnails sized to the image's own shape, click to enlarge; file and voice attachments; on-disk image cache.
- **Unread state**: unread and mention markers in the tree, rail and tabs, a "new since you left" divider, read acks.
- **Input line**: full-width input with `@`/`:`/`#` autocomplete, "is typing" signals, long-message splitting, and file attachments via `/attach`, drag and drop, or Ctrl+V (images and copied files).
- **Message actions**: hover or right-click a message to reply, copy, react, edit or delete; Up in an empty input line selects messages from the keyboard; select mode (Ctrl+Shift+S) copies text across many messages.
- **Navigation**: Ctrl+K quick switcher, Alt+1…9 tabs, pins, search, threads and forum posts.
- **Notifications**: desktop alerts for DMs, mentions and replies that respect your Discord mute settings.
- **Login**: QR code (scan with the Discord mobile app), email/password with MFA, or token.

## Building

Requires [Go](https://go.dev/dl) and Fyne's [system prerequisites](https://docs.fyne.io/started/) (a C compiler and the graphics/X11 development headers on Linux).

```sh
git clone https://github.com/MaciejCwalina/discordo
cd discordo
git switch gui
go build -o discordo-gui ./gui
./discordo-gui
```

Ctrl+V pasting of images uses `xclip` on X11 or `wl-paste` on Wayland.

## Usage

On first launch the sign-in window opens on the **QR** tab: scan the code with the Discord mobile app. The **Password** and **Token** tabs work as alternatives. After a successful login the token is saved, so later launches go straight to your chats.

### Keys

| Key | Action |
| --- | --- |
| Ctrl+K | Quick switcher (jump to any channel or DM) |
| Alt+1…9 | Switch tabs |
| Ctrl+B | Hide / show sidebars |
| Ctrl+Shift+S | Select mode for copying text |
| Up (empty input) | Select messages: ↑/↓ move, `r` reply, `e` edit, `d` delete, `y` copy, Esc leave |
| Esc | Cancel a reply |
| Ctrl+V | Paste text, or attach a copied image / files |

### Commands

Type these in the input line (`/help` lists them):

| Command | Action |
| --- | --- |
| `/name` | Open the DM with that user |
| `/#channel` | Jump to a channel |
| `/attach [path]` | Attach a file (no path opens a file picker); `/clear` drops attachments |
| `/pins`, `/threads`, `/search text` | Pinned messages, threads, message search |
| `/select`, `/sidebar` | Select mode, hide/show sidebars |
| `/notify [on\|off]`, `/last` | Toggle notifications, jump to the last notified channel |
| `/switch` | Quick switcher |
| `/logout` | Log out and forget the saved token |
| `//text` | Send a message that starts with `/` |

## Files

- Token and settings: `$XDG_CONFIG_HOME/discord-gui/` (or `~/.config/discord-gui/`); the token file is readable only by you.
- Image cache: `$XDG_CACHE_HOME/discord-gui/images/` (or `~/.cache/discord-gui/images/`), capped at about 200 MB.

## Terminal client

The original Discordo terminal client is still in this repository (`go build .`). See the [upstream project](https://github.com/ayn2op/discordo) for its installation, configuration and usage.

## License

Copyright (C) 2025-present ayn2op, and contributors to this fork.

This project is licensed under the GNU General Public License v3.0 (GPL-3.0).
See the [LICENSE](./LICENSE) file for the full license text.

JetBrains Mono (in `gui/fonts/`) is licensed under the SIL Open Font License 1.1; see [gui/fonts/OFL.txt](./gui/fonts/OFL.txt).

# Disclaimer

> [!IMPORTANT]
> Automated user accounts or "self-bots" are against Discord's Terms of Service. I am not responsible for any loss caused by using "self-bots" or this client.
