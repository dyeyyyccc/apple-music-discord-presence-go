// Package app wires the daemon together: options, signals and shutdown.
package app

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/presence"
)

// MinPollInterval keeps a typo from spawning osascript in a tight loop.
const MinPollInterval = 500 * time.Millisecond

// Usage is printed for --help and after a usage error.
const Usage = `apple-music-discord-presence

Mirror Apple Music's now-playing track into your Discord Rich Presence.

Options:
  --client-id <id>        Discord application ID (or set DISCORD_CLIENT_ID)
  --poll-interval <ms>    Poll interval, default 2000
  --once                  Poll and publish a single time, then exit
  --help                  Show this message
`

// UsageError is a mistake in the arguments; main exits 2 for it.
type UsageError struct{ msg string }

func (e *UsageError) Error() string { return e.msg }

// Options are the parsed command-line settings.
type Options struct {
	ClientID     string
	PollInterval time.Duration
	Once         bool
	Help         bool
}

// ParseOptions reads flags, falling back to DISCORD_CLIENT_ID for the client
// id. --help short-circuits before the client id is required.
func ParseOptions(args []string, getenv func(string) string) (Options, error) {
	fs := flag.NewFlagSet("apple-music-discord-presence", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	clientID := fs.String("client-id", "", "")
	poll := fs.String("poll-interval", "", "")
	once := fs.Bool("once", false, "")
	help := fs.Bool("help", false, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return Options{Help: true}, nil
		}
		return Options{}, &UsageError{err.Error()}
	}
	if fs.NArg() > 0 {
		return Options{}, &UsageError{fmt.Sprintf("unexpected argument %q", fs.Arg(0))}
	}
	if *help {
		return Options{Help: true}, nil
	}

	opts := Options{ClientID: *clientID, PollInterval: presence.DefaultPollInterval, Once: *once}
	if opts.ClientID == "" {
		opts.ClientID = getenv("DISCORD_CLIENT_ID")
	}
	if opts.ClientID == "" {
		return Options{}, &UsageError{"A Discord application ID is required. " +
			"Pass --client-id <id> or set DISCORD_CLIENT_ID. " +
			"Create an application at https://discord.com/developers/applications."}
	}
	if *poll != "" {
		ms, err := strconv.Atoi(*poll)
		if err != nil {
			return Options{}, &UsageError{fmt.Sprintf(
				"--poll-interval must be an integer number of milliseconds, got %q", *poll)}
		}
		opts.PollInterval = time.Duration(ms) * time.Millisecond
		if opts.PollInterval < MinPollInterval {
			return Options{}, &UsageError{"--poll-interval must be at least 500ms"}
		}
	}
	return opts, nil
}
