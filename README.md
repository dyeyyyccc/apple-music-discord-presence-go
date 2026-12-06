# apple-music-discord-presence (Go)

Mirror Apple Music's now-playing track into your Discord Rich Presence:
title, artist, album, cover art and a live progress bar.

This is a Go port of
[apple-music-discord-presence](https://github.com/dyeyyyccc/apple-music-discord-presence),
which is written in TypeScript. Behaviour, flags and log lines match the
original; the differences are listed [below](#differences-from-the-typescript-version).

## Requirements

- macOS with the Music app
- The Discord desktop app, running (presence goes over its local IPC socket;
  Discord in a browser does not work)

## Install

This downloads the latest release, installs it to `~/.local/bin`, and sets it
to start at login:

```bash
curl -fsSL https://raw.githubusercontent.com/dyeyyyccc/apple-music-discord-presence-go/main/scripts/install.sh | sh
```

macOS asks once to let it control Music: click Allow. After that, play a
song and it appears on your Discord profile as "Listening to Apple Music".

To remove it:

```bash
curl -fsSL https://raw.githubusercontent.com/dyeyyyccc/apple-music-discord-presence-go/main/scripts/install.sh | sh -s uninstall
```

### Other ways to run it

With Go 1.26+ installed:

```bash
go install github.com/dyeyyyccc/apple-music-discord-presence-go/cmd/apple-music-discord-presence@latest
```

```bash
~/go/bin/apple-music-discord-presence
```

Or download a build from the
[releases page](https://github.com/dyeyyyccc/apple-music-discord-presence-go/releases).
The builds are not signed with an Apple developer certificate, so a copy
downloaded through a browser has to be allowed once in System Settings →
Privacy & Security.

```
Options:
  --client-id <id>        Use your own Discord application ID instead of the
                          built-in one (or set DISCORD_CLIENT_ID)
  --poll-interval <ms>    Poll interval, default 2000
  --once                  Poll and publish a single time, then exit
  --version               Print the version and exit
  --help                  Show this message
```

To show a different name than "Apple Music" on your profile, create an
application at <https://discord.com/developers/applications> and pass its
Application ID with `--client-id`.

## Troubleshooting

- **Nothing shows on your profile.** Check Discord → User Settings → Activity
  Privacy → "Share my activity", and that the Discord desktop app is open.
- **"Not authorized to control Music.app".** Enable Music under System
  Settings → Privacy & Security → Automation, then start it again.
- **A generic icon instead of the cover.** The album is not in Apple's
  catalogue (local files, bootlegs).
- **Background log:** `~/Library/Logs/apple-music-discord-presence.log`

## How it works

```
Music.app ──osascript──▶ music ──▶ presence.Loop ──▶ discord.Dispatcher ──▶ discord.Sink ──▶ Discord IPC socket
                                        │
                                        └──▶ artwork.Provider ──▶ iTunes Search API
```

| Package | Job |
| --- | --- |
| `internal/music` | Runs one AppleScript per poll and parses its output defensively. |
| `internal/artwork` | Finds the album cover via the iTunes Search API (an album search, then song searches as fallbacks), verifies the match, caches hits and misses for 24 h. |
| `internal/presence` | Decides whether a sample is worth publishing: track, state or metadata changed, or the user seeked. |
| `internal/discord` | Builds the activity, rate-limits updates to one per 4 s while never dropping the latest, and speaks Discord's IPC protocol with reconnect and backoff. |
| `internal/app` | Flags, signals and bounded shutdown. |

## Why Go

- **One file to install.** The macOS arm64 build is a single 6.1 MB binary
  (`-trimpath -ldflags="-s -w"`). The TypeScript version needs Node 20+ and
  its `node_modules` on the machine.
- **One small dependency.** The Discord IPC client is about 250 lines in
  [`internal/discord/ipc.go`](internal/discord/ipc.go) instead of a library.
  The only module outside the standard library is `golang.org/x/text`, for
  Unicode normalisation when matching artist names.
- **No crash guards.** The TypeScript version installs process-level
  handlers so a socket error thrown from inside the RPC library does not kill
  the daemon. Here a broken socket is an ordinary `error` returned from a
  write, so that whole mechanism is gone.
- **Deterministic timing tests.** The rate limiter is tested with
  `testing/synctest` on a virtual clock: no sleeps, no flakiness.

## Differences from the TypeScript version

- A failed artwork lookup (network error, non-200) is **not** cached, so it
  is retried on the next track change. The original caches it as a miss for
  24 hours. A genuine "not in the catalogue" answer is still cached.
- Flags may be written with one dash or two (`-once`, `--once`), as is usual
  for Go's `flag` package.
- A Discord application ID is built in, so `--client-id` is optional.
- Updates are sent at most every 4 s rather than every 15 s, so a skipped
  track shows up sooner.
- Album covers fall back to a song search when the album search finds
  nothing.
- An install script replaces the hand-edited launchd file.

## Development

```bash
go test -race ./...
```

```bash
go build ./cmd/apple-music-discord-presence
```

A release is built and published by CI when a `v*` tag is pushed.

## License

[MIT](LICENSE)
