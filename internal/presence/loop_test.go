package presence

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/discord"
	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/logx"
	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/music"
)

func TestMain(m *testing.M) {
	logx.SetOutput(io.Discard)
	os.Exit(m.Run())
}

func np(mod func(*music.NowPlaying)) *music.NowPlaying {
	n := &music.NowPlaying{
		PersistentID: "ID1", Title: "Song", Artist: "Artist", Album: "Album",
		DurationSec: 200, PositionSec: 10, State: music.Playing,
	}
	if mod != nil {
		mod(n)
	}
	return n
}

func TestHasMeaningfulChange(t *testing.T) {
	const poll = 2 * time.Second
	at := func(pos float64) *music.NowPlaying { return np(func(n *music.NowPlaying) { n.PositionSec = pos }) }
	paused := func(pos float64) *music.NowPlaying {
		return np(func(n *music.NowPlaying) { n.State, n.PositionSec = music.Paused, pos })
	}
	cases := []struct {
		name       string
		prev, next *music.NowPlaying
		want       bool
	}{
		{"two idle samples", nil, nil, false},
		{"playback starts", nil, np(nil), true},
		{"playback stops", np(nil), nil, true},
		{"steady playback", at(10), at(12), false},
		{"track changes", np(nil), np(func(n *music.NowPlaying) { n.PersistentID = "ID2" }), true},
		{"state changes", np(nil), paused(10), true},
		{"metadata edited in place", np(nil), np(func(n *music.NowPlaying) { n.Title = "Song (Remastered)" }), true},
		{"seek forward", at(10), at(60), true},
		{"seek backward", at(60), at(10), true},
		{"poll jitter", at(10), at(14.5), false},
		{"drift while paused", paused(10), paused(90), false},
		{"track repeats itself", at(198), at(0), true},
	}
	for _, c := range cases {
		if got := HasMeaningfulChange(c.prev, c.next, poll); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// script is a Source that replays a fixed sequence of results.
type script struct {
	steps []step
	i     int
}
type step struct {
	np  *music.NowPlaying
	err error
}

func (s *script) Read(context.Context) (*music.NowPlaying, error) {
	st := s.steps[min(s.i, len(s.steps)-1)]
	s.i++
	return st.np, st.err
}

type art struct {
	url   string
	calls int
}

func (a *art) Resolve(context.Context, string, string, string) string { a.calls++; return a.url }

// rig drives a Loop with a clock that advances 2s per tick.
type rig struct {
	loop      *Loop
	now       time.Time
	submitted []*discord.Activity
	art       *art
}

func newRig(steps ...step) *rig {
	r := &rig{now: time.UnixMilli(1_700_000_000_000), art: &art{}}
	r.loop = &Loop{
		Source:  &script{steps: steps},
		Artwork: r.art,
		Submit:  func(a *discord.Activity) { r.submitted = append(r.submitted, a) },
		Now:     func() time.Time { return r.now },
	}
	return r
}

func (r *rig) tick(t *testing.T) {
	t.Helper()
	if err := r.loop.Tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}
	r.now = r.now.Add(2 * time.Second)
}

func TestTickSubmitsWhenPlaybackStartsWithArtwork(t *testing.T) {
	r := newRig(step{np: np(nil)})
	r.art.url = "https://art"
	r.tick(t)
	if len(r.submitted) != 1 || r.submitted[0].Details != "Song" || r.submitted[0].LargeImageKey != "https://art" {
		t.Fatalf("submitted %+v", r.submitted)
	}
	if want := int64(1_700_000_000_000 - 10_000); r.submitted[0].StartTimestamp != want {
		t.Errorf("start = %d, want %d", r.submitted[0].StartTimestamp, want)
	}
}

func TestTickSubmitsNothingDuringSteadyPlayback(t *testing.T) {
	r := newRig(step{np: np(nil)}, step{np: np(func(n *music.NowPlaying) { n.PositionSec = 12 })})
	r.tick(t)
	r.tick(t)
	if len(r.submitted) != 1 {
		t.Fatalf("%d submissions, want 1", len(r.submitted))
	}
}

func TestTickSubmitsNilWhenPlaybackStops(t *testing.T) {
	r := newRig(step{np: np(nil)}, step{})
	r.tick(t)
	r.tick(t)
	if len(r.submitted) != 2 || r.submitted[1] != nil {
		t.Fatalf("submitted %+v", r.submitted)
	}
}

func TestTickClearsWhilePausedAndRepublishesOnResume(t *testing.T) {
	r := newRig(
		step{np: np(nil)},
		step{np: np(func(n *music.NowPlaying) { n.State, n.PositionSec = music.Paused, 12 })},
		step{np: np(func(n *music.NowPlaying) { n.State, n.PositionSec = music.Paused, 12 })},
		step{np: np(func(n *music.NowPlaying) { n.PositionSec = 12 })},
	)
	for range 4 {
		r.tick(t)
	}
	if len(r.submitted) != 3 || r.submitted[0] == nil || r.submitted[1] != nil || r.submitted[2] == nil {
		t.Fatalf("want publish, clear, publish; got %+v", r.submitted)
	}
	// On resume the bar restarts from the paused position, not from where
	// the old timestamps would have put it.
	if want := r.now.Add(-2*time.Second).UnixMilli() - 12_000; r.submitted[2].StartTimestamp != want {
		t.Errorf("resume start = %d, want %d", r.submitted[2].StartTimestamp, want)
	}
}

func TestTickSubmitsNothingWhenIdleFromTheStart(t *testing.T) {
	r := newRig(step{})
	r.tick(t)
	r.tick(t)
	if len(r.submitted) != 0 {
		t.Fatalf("submitted %+v", r.submitted)
	}
}

func TestTickSkipsArtworkWithoutAnAlbum(t *testing.T) {
	r := newRig(step{np: np(func(n *music.NowPlaying) { n.Album = "" })})
	r.tick(t)
	if r.art.calls != 0 || len(r.submitted) != 1 {
		t.Fatalf("artwork calls %d, submissions %d", r.art.calls, len(r.submitted))
	}
}

func TestTickStillSubmitsWhenArtworkIsUnresolved(t *testing.T) {
	r := newRig(step{np: np(nil)})
	r.tick(t)
	if len(r.submitted) != 1 || r.submitted[0].LargeImageKey != "" {
		t.Fatalf("submitted %+v", r.submitted)
	}
}

func TestTickAbsorbsASourceErrorAndKeepsThePreviousState(t *testing.T) {
	r := newRig(
		step{np: np(nil)},
		step{err: errors.New("boom")},
		step{np: np(func(n *music.NowPlaying) { n.PositionSec = 14 })},
	)
	r.tick(t)
	r.tick(t)
	r.tick(t)
	// One publish only: the failed poll neither cleared the presence nor
	// made the next sample look like a change.
	if len(r.submitted) != 1 {
		t.Fatalf("%d submissions, want 1", len(r.submitted))
	}
}

func TestTickPropagatesNotAuthorized(t *testing.T) {
	r := newRig(step{err: music.ErrNotAuthorized})
	if err := r.loop.Tick(context.Background()); !errors.Is(err, music.ErrNotAuthorized) {
		t.Fatalf("got %v", err)
	}
}

func TestInvalidateRepublishesUnchangedState(t *testing.T) {
	r := newRig(step{np: np(nil)}, step{np: np(func(n *music.NowPlaying) { n.PositionSec = 12 })})
	r.tick(t)
	r.loop.Invalidate()
	r.tick(t)
	if len(r.submitted) != 2 || r.submitted[1] == nil {
		t.Fatalf("submitted %+v", r.submitted)
	}
}

func TestRunClearsThePresenceWhenAuthorizationIsLost(t *testing.T) {
	r := newRig(step{np: np(nil)}, step{err: music.ErrNotAuthorized})
	r.loop.Interval = time.Millisecond
	err := r.loop.Run(context.Background())
	if !errors.Is(err, music.ErrNotAuthorized) {
		t.Fatalf("got %v", err)
	}
	if len(r.submitted) != 2 || r.submitted[0] == nil || r.submitted[1] != nil {
		t.Fatalf("submitted %+v", r.submitted)
	}
}

func TestRunStopsWhenCancelled(t *testing.T) {
	r := newRig(step{})
	r.loop.Interval = time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.loop.Run(ctx) }()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}
