# apple-music-discord-presence (Go)

Show the song you play in Apple Music on your Discord profile: title,
artist, album, cover art and a live progress bar.

It is a single binary for macOS with no runtime dependencies. It is a Go port
of the TypeScript
[apple-music-discord-presence](https://github.com/dyeyyyccc/apple-music-discord-presence)
([differences](#differences-from-the-typescript-version)).

**For AI agents:** [`llms.txt`](llms.txt) indexes these docs. This README is
the full documentation in one file.

```bash
# Install, start now, and start again at every login
curl -fsSL https://raw.githubusercontent.com/dyeyyyccc/apple-music-discord-presence-go/main/scripts/install.sh | sh

# Check the installed version
~/.local/bin/apple-music-discord-presence --version

# Read the background log
tail -f ~/Library/Logs/apple-music-discord-presence.log

# Remove it
curl -fsSL https://raw.githubusercontent.com/dyeyyyccc/apple-music-discord-presence-go/main/scripts/install.sh | sh -s uninstall
```

Your Discord profile then shows:

```
Listening to Apple Music
Lost
Frank Ocean
channel ORANGE
00:35 ━━━━━━─────────── 03:54
```

## Contents

- **Getting started:** [Requirements](#requirements) · [Install](#install) · [Quickstart](#quickstart)
- **How-to guides:** [Update](#update) · [Remove](#remove) · [Use your own app name](#use-your-own-app-name) · [Run in a terminal](#run-in-a-terminal) · [Troubleshooting](#troubleshooting)
- **Explanation:** [How it works](#how-it-works) · [Limits](#limits) · [Why Go](#why-go) · [Differences from the TypeScript version](#differences-from-the-typescript-version)
- **Reference:** [Options](#options) · [Environment variables](#environment-variables) · [Files](#files) · [Exit codes](#exit-codes) · [Timings and limits](#timings-and-limits)
- **Project:** [Development](#development) · [Releases](#releases) · [License](#license)

---

# Getting started

## Requirements

- macOS with the Music app.
- The Discord desktop app, open and logged in. Discord in a browser does not
  work: the program talks to the desktop app over a local socket.
- Discord → User Settings → Activity Privacy → **Share my activity** turned on.

## Install

Run:

```bash
curl -fsSL https://raw.githubusercontent.com/dyeyyyccc/apple-music-discord-presence-go/main/scripts/install.sh | sh
```

Expected output:

```
Downloading apple-music-discord-presence (arm64)...
Installed. It is running now and will start again at login.
macOS will ask once to let it control Music: click Allow.
Log: /Users/you/Library/Logs/apple-music-discord-presence.log
```

The script downloads the latest release for your Mac (Apple Silicon or
Intel), copies it to `~/.local/bin`, and registers a login item with
`launchctl`. It does not need `sudo`.

## Quickstart

1. Install it (above).
2. Play a song in the Music app.
3. When macOS asks to let `apple-music-discord-presence` control Music,
   click **Allow**.
4. Look at your Discord profile. The song appears within about 5 seconds.

You do not need to keep a terminal open. The program runs in the background
and starts again when you log in.

---

# How-to guides

## Update

Run the install command again. It stops the running copy, replaces it with
the latest release, and starts it again.

```bash
curl -fsSL https://raw.githubusercontent.com/dyeyyyccc/apple-music-discord-presence-go/main/scripts/install.sh | sh
```

## Remove

```bash
curl -fsSL https://raw.githubusercontent.com/dyeyyyccc/apple-music-discord-presence-go/main/scripts/install.sh | sh -s uninstall
```

This stops the program and deletes the binary and the login item. It keeps
the log file.

## Use your own app name

Your profile says "Listening to" followed by the name of a Discord
application. The built-in application is named "Apple Music". To show a
different name:

1. Go to <https://discord.com/developers/applications> and click
   **New Application**.
2. Enter the name to show, then click **Create**.
3. Copy the **Application ID** from the General Information page.
4. Install with that ID:

```bash
curl -fsSL https://raw.githubusercontent.com/dyeyyyccc/apple-music-discord-presence-go/main/scripts/install.sh | DISCORD_CLIENT_ID=123456789012345678 sh
```

## Run in a terminal

Use this to test, or to run it without a login item. Stop the background
copy first, so two copies do not write to your profile.

```bash
curl -fsSL https://raw.githubusercontent.com/dyeyyyccc/apple-music-discord-presence-go/main/scripts/install.sh | sh -s uninstall
```

With Go 1.26 or later, install and run:

```bash
go install github.com/dyeyyyccc/apple-music-discord-presence-go/cmd/apple-music-discord-presence@latest
```

```bash
~/go/bin/apple-music-discord-presence
```

Expected output:

```
2026-12-06T08:48:01.120Z INFO  [cli] polling Music.app every 2000ms
2026-12-06T08:48:01.493Z INFO  [discord] connected to Discord
```

Press Ctrl+C to stop. This also clears the song from your profile.

To publish once and exit, add `--once`. Builds from the
[releases page](https://github.com/dyeyyyccc/apple-music-discord-presence-go/releases)
are not signed with an Apple developer certificate. If you download one in a
browser, allow it once in System Settings → Privacy & Security.

## Troubleshooting

Read the log first:

```bash
tail -30 ~/Library/Logs/apple-music-discord-presence.log
```

| Symptom | Cause | Fix |
| --- | --- | --- |
| Nothing on your profile; log says `no Discord IPC socket found` | The Discord desktop app is not open. | Open the Discord desktop app. The program reconnects within 10 s. |
| Nothing on your profile; no errors in the log | Activity sharing is off. | Discord → User Settings → Activity Privacy → turn on **Share my activity**. |
| Log says `Not authorized to control Music.app` | You clicked Don't Allow. | System Settings → Privacy & Security → Automation → enable **Music** for `apple-music-discord-presence`. Then run the install command again. |
| Red music-note icon instead of the cover | Apple's search did not return the album. Local files and some singles are not in it. | None. See [Limits](#limits). |
| `Bootstrap failed: 5` during install | An old version of the install script. | Run the install command again. |
| The song shows twice or flickers | Two copies are running. | Stop any copy running in a terminal. |

---

# Explanation

## How it works

```
Music.app ──osascript──▶ music ──▶ presence.Loop ──▶ discord.Dispatcher ──▶ discord.Sink ──▶ Discord IPC socket
                                        │
                                        └──▶ artwork.Provider ──▶ iTunes Search API
```

1. Every 2 seconds, the program runs one AppleScript that asks the Music app
   for the current track, its position and the player state.
2. It compares the result with the previous one. It sends an update only if
   the track, the player state or the metadata changed, or if you seeked
   more than 3 seconds. A paused song counts as nothing playing, so the
   program clears your profile.
3. For a new album, it finds the cover in Apple's public iTunes Search API.
   It verifies that the artist and the album match before it uses a result.
4. It sends the update to the Discord desktop app over Discord's local IPC
   socket. Updates are spaced at least 4 seconds apart. If several arrive in
   that time, only the newest is sent.
5. If Discord closes or restarts, the program reconnects with backoff and
   sends the current song again.

| Package | Job |
| --- | --- |
| `internal/music` | Runs the AppleScript and parses its output. Rejects output it cannot parse with confidence. |
| `internal/artwork` | Searches for the cover (an album search, two song searches, then the album lists of artists with the same name), verifies the match, and caches the result for 24 h. |
| `internal/presence` | Decides whether a sample is worth sending. |
| `internal/discord` | Builds the activity, rate-limits updates, and speaks Discord's IPC protocol with reconnect and backoff. |
| `internal/app` | Options, signals and bounded shutdown. |

**Where your data goes:** the artist, album and song title go to Apple's
iTunes Search API to find the cover. The song details and cover URL go to the
Discord desktop app on your Mac, which publishes them to your profile like
any other activity. The program sends nothing else.

## Limits

- **macOS only.** The program reads the Music app through AppleScript.
- **Discord desktop app only.** Discord in a browser has no local socket.
- **Covers come from Apple's catalogue.** Discord accepts only a public image
  URL, so the program cannot use the cover file stored on your Mac. Local
  files, bootlegs, covers you set yourself and some singles show the red
  music-note icon instead.
- **Updates are not instant.** A track change appears after 2 to 6 seconds:
  up to 2 s until the next poll, and up to 4 s of rate limiting.
- **Discord shows the progress bar.** The program sends start and end times.
  Discord moves the bar. Live radio has no duration, so it has no bar.
- **A paused song is hidden.** Discord cannot show a stopped timer: without
  start and end times it shows its own timer, which keeps counting. So the
  program clears your profile while the music is paused and shows the song
  again when you resume.

## Why Go

- **One file to install.** The Apple Silicon build is a single 6.1 MB
  binary. The TypeScript version needs Node 20+ and `node_modules`.
- **One small dependency.** The Discord IPC client is about 250 lines in
  [`internal/discord/ipc.go`](internal/discord/ipc.go). The only module
  outside the standard library is `golang.org/x/text`, for Unicode
  normalization when matching artist names.
- **No crash guards.** In the TypeScript version, a socket error thrown
  inside the RPC library could stop the process, so it installs
  process-level handlers. In Go, a broken socket is an `error` returned from
  a write. The handlers are not needed.
- **Deterministic timing tests.** The rate limiter is tested with
  `testing/synctest` on a virtual clock, with no real sleeps.

## Differences from the TypeScript version

- A Discord application ID is built in, so `--client-id` is optional.
- A paused song is cleared from your profile. The original showed it with a
  timer that kept counting.
- Updates are spaced 4 s apart, not 15 s, so a skipped track appears sooner.
- Covers have two fallback searches when the album search finds nothing.
- A failed cover search (network error, non-200 status) is not cached. It is
  tried again on the next track change. An answer of "not in the catalogue"
  is still cached for 24 h.
- Options work with one dash or two (`-once` or `--once`), as usual for Go's
  `flag` package.
- An install script replaces the launchd file you had to edit by hand.

---

# Reference

## Options

This block is the program's `--help` text. A test fails if they differ.

<!-- options:start -->
```
Options:
  --client-id <id>        Use your own Discord application ID instead of the
                          built-in one (or set DISCORD_CLIENT_ID)
  --poll-interval <ms>    Poll interval, default 2000
  --once                  Poll and publish a single time, then exit
  --version               Print the version and exit
  --help                  Show this message
```
<!-- options:end -->

`--poll-interval` must be an integer of at least 500. The built-in
application ID is `1557620682530226276`.

## Environment variables

| Variable | Used by | Effect |
| --- | --- | --- |
| `DISCORD_CLIENT_ID` | the program, the install script | Discord application ID. `--client-id` overrides it. The install script writes it into the login item. |
| `XDG_RUNTIME_DIR`, `TMPDIR`, `TMP`, `TEMP` | the program | Folders searched for Discord's socket, `discord-ipc-0` to `discord-ipc-9`, then `/tmp`. |

## Files

| Path | Written by | Contents |
| --- | --- | --- |
| `~/.local/bin/apple-music-discord-presence` | install script | The program. |
| `~/Library/LaunchAgents/com.github.apple-music-discord-presence.plist` | install script | Login item. Starts the program at login and restarts it if it crashes. |
| `~/Library/Logs/apple-music-discord-presence.log` | the program, when run by the login item | Log. One line per event: time, level, component, message. |

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Stopped normally, or `--once` succeeded or had nothing to send. |
| 1 | Not allowed to control Music, or `--once` could not send to Discord. The login item starts the program again after this code, at most once every 30 s. |
| 2 | Invalid options. The usage text is printed to standard error. |

## Timings and limits

| Setting | Value |
| --- | --- |
| Poll interval | 2 s (minimum 0.5 s) |
| Minimum time between Discord updates | 4 s |
| Seek that counts as a change | more than 3 s from the expected position |
| AppleScript timeout | 4 s |
| Cover search timeout | 5 s per request; up to 4 searches, then up to 5 artist album lists |
| Cover cache | 24 h, per artist and album |
| Discord text field length | 128 characters; longer text ends in `…` |
| Reconnect backoff | 1 s, doubling to 60 s, ±15% jitter |
| Reconnect check | every 10 s |
| Shutdown | each step limited to 2 s; a second Ctrl+C exits at once |

---

# Project

## Development

```bash
go test -race ./...
```

```bash
go build ./cmd/apple-music-discord-presence
```

CI runs `go vet`, the tests and a build on Ubuntu and macOS for every push.
The tests include two documentation checks:

- The [Options](#options) block in this README must equal the `--help` text.
- [`llms.txt`](llms.txt) must mention every option.

When you change an option, update both files in the same commit.

## Releases

Push a tag that starts with `v`. CI then tests, builds for Apple Silicon and
Intel, and publishes a GitHub release with checksums. The install script
always downloads the latest release.

```bash
git tag v0.1.2 && git push origin v0.1.2
```

## License

[MIT](LICENSE)
