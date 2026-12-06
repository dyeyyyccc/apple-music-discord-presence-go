# apple-music-discord-presence (Go)

Mirror Apple Music's now-playing track into your Discord Rich Presence:
title, artist, album, cover art and a live progress bar.

This is a Go port of
[apple-music-discord-presence](https://github.com/dyeyyyccc/apple-music-discord-presence),
which is written in TypeScript. Behaviour, flags and log lines match the
original; the differences are listed [below](#differences-from-the-typescript-version).

## Status

- Unit tests pass on Linux with the race detector (`go test -race ./...`).
- The built binary has been run end to end on Linux against a stand-in
  `osascript` and a stand-in Discord IPC socket: handshake, publish, clear on
  SIGTERM, and a real iTunes artwork lookup.
- **Not yet run on a Mac against the real Music.app and Discord client.**
  That is the next step before calling this finished.

## Requirements

- macOS with Music.app
- The Discord desktop app, running (presence goes over its local IPC socket)
- A Discord application ID from <https://discord.com/developers/applications>
- Go 1.26+ to build. Nothing is needed at run time.

## Install and run

```bash
go install github.com/dyeyyyccc/apple-music-discord-presence-go/cmd/apple-music-discord-presence@latest
```

```bash
apple-music-discord-presence --client-id <your application id>
```

```
Options:
  --client-id <id>        Discord application ID (or set DISCORD_CLIENT_ID)
  --poll-interval <ms>    Poll interval, default 2000
  --once                  Poll and publish a single time, then exit
  --help                  Show this message
```

The first run triggers a macOS prompt asking to let your terminal control
Music. If you decline, the program exits and tells you where to grant it.

To start it at login, fill in the placeholders in
[`scripts/com.github.apple-music-discord-presence.plist`](scripts/com.github.apple-music-discord-presence.plist)
and load it with `launchctl`.

## How it works

```
Music.app ──osascript──▶ music ──▶ presence.Loop ──▶ discord.Dispatcher ──▶ discord.Sink ──▶ Discord IPC socket
                                        │
                                        └──▶ artwork.Provider ──▶ iTunes Search API
```

| Package | Job |
| --- | --- |
| `internal/music` | Runs one AppleScript per poll and parses its output defensively. |
| `internal/artwork` | Finds the album cover via the iTunes Search API (album search, then a song search as a fallback), verifies the match, caches hits and misses for 24 h. |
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
- The launchd file points at the binary directly rather than at `node`.

## Development

```bash
go test -race ./...
```

```bash
go build ./cmd/apple-music-discord-presence
```
