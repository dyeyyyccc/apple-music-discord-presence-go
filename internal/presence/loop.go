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
	// maxUnconfirmed is how long failed polls may keep showing the last
	// song. One AppleScript timeout (4s) fits under it. A player that
	// never reports a track again, such as some live radio, is cleared.
	maxUnconfirmed = 8 * time.Second
)

// HasMeaningfulChange reports whether next differs from prev in a way worth
// publishing. elapsed is the time between the two samples; it lets a seek be
// told apart from ordinary playback progress. A drift that stays inside the
// tolerance on every poll, but adds up against the timeline Discord is
// showing, is handled by Loop rather than here.
func HasMeaningfulChange(prev, next *music.NowPlaying, elapsed time.Duration) bool {
	if prev == nil || next == nil {
		return prev != next
	}
	if prev.PersistentID != next.PersistentID || prev.State != next.State ||
		prev.Title != next.Title || prev.Artist != next.Artist || prev.Album != next.Album ||
		prev.AlbumArtist != next.AlbumArtist || prev.MediaKind != next.MediaKind ||
		math.Abs(prev.DurationSec-next.DurationSec) > 0.5 {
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

	// Anchor is the sample whose timestamps were last submitted. Comparing
	// later samples to the previous poll hides a frozen or looping playhead:
	// each step is only ~2s off, which is inside the seek tolerance, so the
	// bar Discord is drawing never gets corrected.
	hasAnchor   bool
	anchorAt    time.Time
	anchorPos   float64
	anchorID    string
	anchorTitle string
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
	next, err := l.Source.Read(ctx)
	// Position was sampled during Read. Time taken after that, and before the
	// cover lookup, is what Discord's bar should be based on. A slow lookup
	// must not move the timestamps forward without the playhead.
	sampledAt := clock()
	if errors.Is(err, music.ErrNotAuthorized) {
		return err
	}
	if err != nil {
		l.logger().Warn("poll failed: %v", err)
		// A blip keeps the current song. A long run of failures means we
		// are no longer sure it is playing, so the profile is cleared
		// instead of sticking on a track that may have ended.
		if l.unconfirmedSince(sampledAt) > maxUnconfirmed {
			l.mu.Lock()
			l.last, l.lastAt = nil, time.Time{}
			l.hasAnchor = false
			l.mu.Unlock()
			l.Submit(nil)
		}
		return nil
	}

	l.mu.Lock()
	var elapsed time.Duration
	if !l.lastAt.IsZero() {
		elapsed = sampledAt.Sub(l.lastAt)
	}
	changed := HasMeaningfulChange(l.last, next, elapsed)
	if !changed && l.driftLocked(next, sampledAt) {
		changed = true
	}
	l.last, l.lastAt = next, sampledAt
	l.mu.Unlock()

	if !changed {
		return nil
	}
	// A paused track is cleared rather than shown. Discord has no paused
	// state: an activity without timestamps gets Discord's own elapsed
	// timer, which keeps counting while the music is stopped.
	if next == nil || next.State == music.Paused {
		l.clearAnchor()
		l.Submit(nil)
		return nil
	}
	var art string
	if l.Artwork != nil && next.Album != "" && music.ShowsCatalogArtwork(next.MediaKind) {
		if artist := next.ArtworkArtist(); artist != "" {
			art = l.Artwork.Resolve(ctx, artist, next.Album, next.Title)
		}
	}
	l.setAnchor(next, sampledAt)
	a := discord.BuildActivity(*next, art, sampledAt.UnixMilli())
	l.Submit(&a)
	return nil
}

// driftLocked reports whether playback has moved more than the seek tolerance
// from the timeline last sent to Discord. Callers hold l.mu. Live items have
// no duration and no bar, so republishing them would only spend rate limit.
func (l *Loop) driftLocked(next *music.NowPlaying, at time.Time) bool {
	if !l.hasAnchor || next == nil || next.State != music.Playing || next.DurationSec <= 0 {
		return false
	}
	if next.PersistentID != l.anchorID || next.Title != l.anchorTitle {
		return false
	}
	predicted := l.anchorPos + at.Sub(l.anchorAt).Seconds()
	return math.Abs(next.PositionSec-predicted) > SeekToleranceSec
}

func (l *Loop) unconfirmedSince(now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last == nil || l.lastAt.IsZero() {
		return 0
	}
	return now.Sub(l.lastAt)
}

func (l *Loop) setAnchor(np *music.NowPlaying, at time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.hasAnchor = true
	l.anchorAt = at
	l.anchorPos = np.PositionSec
	l.anchorID = np.PersistentID
	l.anchorTitle = np.Title
}

func (l *Loop) clearAnchor() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.hasAnchor = false
}

// Invalidate forgets the last sample, so the next tick republishes the
// current track even if nothing changed. Called when a write did not land.
func (l *Loop) Invalidate() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.last, l.lastAt = nil, time.Time{}
	l.hasAnchor = false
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
