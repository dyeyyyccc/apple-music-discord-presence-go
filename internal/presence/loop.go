// Package presence turns Music.app observations into presence updates.
package presence

import (
	"context"
	"errors"
	"math"
	"sync"
	"time"

	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/discord"
	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/logx"
	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/music"
)

const (
	// SeekToleranceSec is how far the position may drift from where steady
	// playback would put it before it counts as a seek.
	SeekToleranceSec    = 3.0
	DefaultPollInterval = 2 * time.Second
)

// HasMeaningfulChange reports whether next differs from prev in a way worth
// publishing. elapsed is the time between the two samples; it lets a seek be
// told apart from ordinary playback progress.
func HasMeaningfulChange(prev, next *music.NowPlaying, elapsed time.Duration) bool {
	if prev == nil || next == nil {
		return prev != next
	}
	if prev.PersistentID != next.PersistentID || prev.State != next.State ||
		prev.Title != next.Title || prev.Artist != next.Artist || prev.Album != next.Album {
		return true
	}
	if next.State == music.Playing {
		expected := prev.PositionSec + elapsed.Seconds()
		return math.Abs(next.PositionSec-expected) > SeekToleranceSec
	}
	return false
}

// Source reads the current track. See music.AppleScriptSource.
type Source interface {
	Read(ctx context.Context) (*music.NowPlaying, error)
}

// ArtworkResolver returns a cover URL or "".
type ArtworkResolver interface {
	Resolve(ctx context.Context, artist, album, title string) string
}

// Loop polls the source and submits an activity (or nil, to clear) whenever
// something meaningful changes.
type Loop struct {
	Source   Source
	Artwork  ArtworkResolver
	Submit   func(*discord.Activity)
	Now      func() time.Time // defaults to time.Now
	Interval time.Duration    // defaults to DefaultPollInterval

	mu     sync.Mutex
	last   *music.NowPlaying
	lastAt time.Time
	log    *logx.Logger
}

func (l *Loop) logger() *logx.Logger {
	if l.log == nil {
		l.log = logx.New("loop")
	}
	return l.log
}

// Tick takes one sample. The only error it returns is
// music.ErrNotAuthorized; other read failures are logged and the previous
// state is kept.
func (l *Loop) Tick(ctx context.Context) error {
	clock := l.Now
	if clock == nil {
		clock = time.Now
	}
	now := clock()
	next, err := l.Source.Read(ctx)
	if errors.Is(err, music.ErrNotAuthorized) {
		return err
	}
	if err != nil {
		l.logger().Warn("poll failed: %v", err)
		return nil
	}

	l.mu.Lock()
	var elapsed time.Duration
	if !l.lastAt.IsZero() {
		elapsed = now.Sub(l.lastAt)
	}
	changed := HasMeaningfulChange(l.last, next, elapsed)
	l.last, l.lastAt = next, now
	l.mu.Unlock()

	if !changed {
		return nil
	}
	// A paused track is cleared rather than shown. Discord has no paused
	// state: an activity without timestamps gets Discord's own elapsed
	// timer, which keeps counting while the music is stopped.
	if next == nil || next.State == music.Paused {
		l.Submit(nil)
		return nil
	}
	var art string
	if l.Artwork != nil && next.Album != "" && next.Artist != "" {
		art = l.Artwork.Resolve(ctx, next.Artist, next.Album, next.Title)
	}
	a := discord.BuildActivity(*next, art, clock().UnixMilli())
	l.Submit(&a)
	return nil
}

// Invalidate forgets the last sample, so the next tick republishes the
// current track even if nothing changed. Called when a write did not land.
func (l *Loop) Invalidate() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.last, l.lastAt = nil, time.Time{}
}

// Run ticks immediately and then every Interval until ctx is cancelled, in
// which case it returns nil. If authorization is lost it submits a clear and
// returns music.ErrNotAuthorized. Ticks never overlap: a slow tick delays
// the next one rather than stacking.
func (l *Loop) Run(ctx context.Context) error {
	interval := l.Interval
	if interval <= 0 {
		interval = DefaultPollInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := l.Tick(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			l.Submit(nil)
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
