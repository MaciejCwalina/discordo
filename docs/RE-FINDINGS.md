# Reverse-engineering findings: Discord client protocol

Evidence gathered 2026-12-09 from shipped artifacts on this machine.
Observed facts are cited; inferences and unknowns are marked as such.

## Targets examined

1. **Discord desktop 1.0.172** (`~/.config/discord/app-1.0.172/`)
   - `resources/app.asar` (sha256 `f5a9c45f...bc409672edaffe95047bc`): bootstrapper only.
     Analyzed with REA (`analyze_javascript_application`, evidence
     `ev_ba8faf8f26ce27d88ec2ae9757568cbac208df4e21605c6dc74ccca8407c9542`;
     1554 modules, analysis interrupted by client deadline but complete record retained).
   - `modules/discord_desktop_core-1/discord_desktop_core/core.asar`: Electron shell
     (windows, updates, RPC). No gateway logic — the client renderer is fetched at runtime.
2. **Web client bundle** served by discord.com (same code the renderer runs):
   - `https://discord.com/app` HTML → `GLOBAL_ENV` block + 382 asset JS chunks (19 MB).
   - Main bundle: `web.3d274ae2dd08b124.js` (13.5 MB, minified). Gateway class located
     by byte offset (~7.6 MB) and extracted/beautified for analysis.

## Observed: environment (GLOBAL_ENV from discord.com/app)

- `API_VERSION: 9` (v9, not v10)
- `API_ENDPOINT: //discord.com/api`
- `GATEWAY_ENDPOINT: wss://gateway.discord.gg`
- Connect URL construction (observed in bundle): `wss://gateway.discord.gg/?encoding=json&v=9[&compress=<algo>]`

## Observed: gateway opcodes (enum recovered verbatim from bundle)

| op | name | op | name |
----|------|----|------
| 0 | DISPATCH | 10 | HELLO |
| 1 | HEARTBEAT | 11 | HEARTBEAT_ACK |
| 2 | IDENTIFY | 13 | CALL_CONNECT |
| 3 | PRESENCE_UPDATE | 14 | GUILD_SUBSCRIPTIONS |
| 4 | VOICE_STATE_UPDATE | 18-22 | STREAM_* |
| 5 | VOICE_SERVER_PING | 24 | REQUEST_GUILD_APPLICATION_COMMANDS |
| 6 | RESUME | 28 | REQUEST_FORUM_UNREADS |
| 7 | RECONNECT | 29 | REMOTE_COMMAND |
| 8 | REQUEST_GUILD_MEMBERS | 30-31 | GET_DELETED_ENTITY_IDS / REQUEST_SOUNDBOARD_SOUNDS |
| 9 | INVALID_SESSION | 34-35 | REQUEST_LAST_MESSAGES / SEARCH_RECENT_MEMBERS |
|    |            | 37-43 | GUILD_SUBSCRIPTIONS_BULK / GUILD_CHANNELS_RESYNC / REQUEST_CHANNEL_MEMBER_COUNT / QOS_HEARTBEAT(40) / UPDATE_TIME_SPENT_SESSION_ID(41) / REQUEST_CHANNEL_INFO(43) |

## Observed: connection lifecycle (from beautified gateway class)

- State machine: CLOSED → CONNECTING → IDENTIFYING/RESUMING → SESSION_ESTABLISHED,
  WILL_RECONNECT; backoff 1 s–60 s (`gatewayBackoff = new Backoff(1e3, 6e4)`).
- HELLO (op 10): `{heartbeat_interval}`; if `d.v <= 3` interval × 0.25 (embedded platforms);
  heartbeat starts after HELLO; hello timeout aborts connect.
- IDENTIFY (op 2) payload: `{token, capabilities: 1767421, properties, presence, compress, client_state, qos_token}`.
  `client_state` carries guild_versions/read-state versions when the client can use guild versions.
- READY (dispatch): sets `session_id` (observed: `this.sessionId = e.session_id`),
  `resume_gateway_url` stored as resume URL, state → SESSION_ESTABLISHED.
- RESUME (op 6) payload: `{token, session_id, seq}`. Chosen over identify when a session
  exists and last HEARTBEAT_ACK is recent.
- INVALID_SESSION (op 9): `d` = resumable bool → resume-or-identify, else identify.
- RECONNECT (op 7): immediate reconnect (close code 4000).
- QOS_HEARTBEAT (op 40): `{seq, qos}` variant of heartbeat with active/reasons payload.
- Compression: negotiated via `compress` query param; zlib-stream family (legacy compression flag in IDENTIFY).

## Observed: REST endpoints (bundle string constants)

- Login: `/auth/login` (email+password); remote-auth QR: `/users/@me/remote-auth/login|finish`,
  `wss://remote-auth-gateway.discord.gg`.
- Messages: `/channels/{id}/messages` (GET history, POST send); pins, conversations variants exist.
- Scopes seen: `identify`, `guilds`, `gateway.connect`, `dm_channels.read/write`, etc.

## Reuse decision

discordo (GPL-3.0, ayn2op) builds on **arikawa/v3** — a maintained Discord Go library whose
`session.Session` (gateway: identify/heartbeat/resume/reconnect) and `state.State` (event-driven
cache of guilds/channels/messages) implement exactly the protocol above. discordo adds TLS
fingerprint spoofing (`internal/http`, `internal/tls`) so Discord sees a browser-like client.

This project reuses that stack directly instead of reimplementing the protocol:

- arikawa v3 `session` + `state` — protocol and state cache
- discordo `internal/http.NewClient(token)` — TLS-spoofed REST client with browser User-Agent
- Fyne — low-memory immediate-mode GUI

## Cross-reference

- molangning/reversing-discord (mobile/Hermes targets) corroborates OTA/manifest layout and
  `https://discord.com/api/modules/stable/versions.json` for Electron module versions;
  its friend-finder endpoints (`/friend-suggestions`, `/friend-finder/find-friends`) are noted
  for a possible future "add friend" feature.

## Unknowns / limits

- Renderer-side event dispatch details beyond the gateway class were not fully traced
  (bundle minified; analysis boundary limits apply).
- `capabilities: 1767421` bitmask meaning not decoded.
- Whether Discord currently enforces TLS fingerprinting on the gateway WebSocket itself
  (desktop uses a spoofed dialer for remote-auth; main gateway uses arikawa default).
- Rate-limit specifics per endpoint not captured.
