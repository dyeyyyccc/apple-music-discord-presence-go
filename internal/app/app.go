package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"time"

	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/artwork"
	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/discord"
	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/logx"
	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/music"
	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/presence"
)

const (
	// ReconnectWatchdog is how often a lost Discord connection is retried.
	ReconnectWatchdog = 10 * time.Second
	// ShutdownTimeout bounds each step of a clean exit, so a hung Discord
	// socket cannot keep the process alive after SIGTERM.
	ShutdownTimeout = 2 * time.Second
)

// Presence is what the app needs from the Discord side. *discord.Sink
// implements it.
type Presence interface {
	Set(discord.Activity) bool
	Clear() bool
	Close()
	ReconnectIfNeeded()
}

// Deps are the parts of the world Main touches. Zero-value fields are filled
// with the real implementations.
type Deps struct {
	Getenv      func(string) string
	Stdout      io.Writer
	Stderr      io.Writer
	Signals     <-chan os.Signal // nil means the process is never signalled
	Source      presence.Source
	Artwork     presence.ArtworkResolver
	NewPresence func(clientID string) Presence
	MinInterval time.Duration // dispatcher interval; 0 means the default
}

func (d *Deps) fill() {
	if d.Getenv == nil {
		d.Getenv = os.Getenv
	}
	if d.Stdout == nil {
		d.Stdout = os.Stdout
	}
	if d.Stderr == nil {
		d.Stderr = os.Stderr
	}
	if d.Source == nil {
		d.Source = music.NewAppleScriptSource(nil)
	}
	if d.Artwork == nil {
		d.Artwork = artwork.NewProvider(artwork.ITunes{}.Lookup, 0, nil)
	}
	if d.NewPresence == nil {
		getenv := d.Getenv
		d.NewPresence = func(clientID string) Presence {
			paths := func() []string { return discord.SocketPaths(getenv) }
			return discord.NewSink(discord.IPCDialer(clientID, paths), discord.SinkOptions{})
		}
	}
}

// within runs fn and reports whether it finished inside d. On a timeout fn
// keeps running on its goroutine; the caller is about to exit anyway.
func within(d time.Duration, fn func()) bool {
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// Main runs the program and returns its exit code: 0 on success, 1 on a
// runtime failure, 2 on a usage error.
func Main(ctx context.Context, args []string, deps Deps) int {
	deps.fill()
	log := logx.New("cli")

	opts, err := ParseOptions(args, deps.Getenv)
	var usage *UsageError
	if errors.As(err, &usage) {
		fmt.Fprintf(deps.Stderr, "%s\n\n%s", usage.Error(), Usage)
		return 2
	}
	if opts.Help {
		fmt.Fprint(deps.Stdout, Usage)
		return 0
	}
	if opts.Version {
		fmt.Fprintln(deps.Stdout, "apple-music-discord-presence", Version)
		return 0
	}

	sink := deps.NewPresence(opts.ClientID)
	var attempted, landed atomic.Bool
	var loop *presence.Loop
	dispatcher := discord.NewDispatcher(func(a *discord.Activity) {
		var ok bool
		if a == nil {
			ok = sink.Clear()
		} else {
			ok = sink.Set(*a)
		}
		attempted.Store(true)
		landed.Store(ok)
		if !ok {
			// Forget the sample so the next tick republishes this track
			// instead of leaving the presence blank until the next change.
			loop.Invalidate()
		}
	}, deps.MinInterval)
	loop = &presence.Loop{
		Source:   deps.Source,
		Artwork:  deps.Artwork,
		Submit:   dispatcher.Submit,
		Interval: opts.PollInterval,
	}

	if opts.Once {
		err := loop.Tick(ctx)
		if err != nil {
			log.Error("%v", err)
		}
		dispatcher.FlushNow()
		dispatcher.Stop()
		sink.Close()
		if err != nil || (attempted.Load() && !landed.Load()) {
			return 1
		}
		return 0
	}

	log.Info("polling Music.app every %dms", opts.PollInterval.Milliseconds())
	loopCtx, stopLoop := context.WithCancel(ctx)
	defer stopLoop()
	loopDone := make(chan error, 1)
	go func() { loopDone <- loop.Run(loopCtx) }()

	watchdog := time.NewTicker(ReconnectWatchdog)
	defer watchdog.Stop()

	for {
		select {
		case <-watchdog.C:
			go sink.ReconnectIfNeeded()

		case err := <-loopDone:
			// The loop only ends on its own when authorization is lost; it
			// has already submitted a clear.
			if err != nil {
				log.Error("%v", err)
			}
			within(ShutdownTimeout, dispatcher.FlushNow)
			dispatcher.Stop()
			within(ShutdownTimeout, sink.Close)
			if err != nil {
				return 1
			}
			return 0

		case sig := <-deps.Signals:
			log.Info("received %v, clearing presence", sig)
			stopLoop()
			watchdog.Stop()
			dispatcher.Stop()
			finished := make(chan struct{})
			go func() {
				defer close(finished)
				within(ShutdownTimeout, dispatcher.Drain)
				within(ShutdownTimeout, func() { sink.Clear() })
				within(ShutdownTimeout, sink.Close)
			}()
			select {
			case <-finished:
			case <-deps.Signals: // a second signal means "now"
			}
			return 0
		}
	}
}
