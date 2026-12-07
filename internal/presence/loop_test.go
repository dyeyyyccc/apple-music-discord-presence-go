package presence

import (
	"context"
	"errors"
	"io"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"strings"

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
		{"duration becomes known", np(func(n *music.NowPlaying) { n.DurationSec = 0 }), np(nil), true},
		{"album artist arrives", np(nil), np(func(n *music.NowPlaying) { n.AlbumArtist = "Various Artists" }), true},
		{"nudge inside tolerance", at(10), at(9), false},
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
	url           string
	calls         int
	artist, album string
	title         string
	delay         func()
}

func (a *art) Resolve(_ context.Context, artist, album, title string) string {
	a.calls++
	a.artist, a.album, a.title = artist, album, title
	if a.delay != nil {
		a.delay()
	}
	return a.url
}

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

func TestSlowArtworkDoesNotMoveTheProgressBar(t *testing.T) {
	r := newRig(step{np: np(nil)})
	r.art.delay = func() { r.now = r.now.Add(5 * time.Second) }
	r.tick(t)
	// Position was sampled at the start of the tick (10s in). Five seconds
	// spent finding a cover must not make Discord draw the bar 5s ahead.
	if want := int64(1_700_000_000_000 - 10_000); r.submitted[0].StartTimestamp != want {
		t.Fatalf("start = %d, want %d", r.submitted[0].StartTimestamp, want)
	}
}

func TestTickResyncsAFrozenOrLoopingPlayhead(t *testing.T) {
	frozen := newRig(
		step{np: np(func(n *music.NowPlaying) { n.PositionSec = 10 })},
		step{np: np(func(n *music.NowPlaying) { n.PositionSec = 10 })},
		step{np: np(func(n *music.NowPlaying) { n.PositionSec = 10 })},
	)
	frozen.tick(t)
	frozen.tick(t)
	frozen.tick(t)
	if len(frozen.submitted) != 2 {
		t.Fatalf("frozen playhead: %d submissions, want 2 (publish, then resync once the drift exceeds 3s)", len(frozen.submitted))
	}

	steady := newRig(
		step{np: np(func(n *music.NowPlaying) { n.PositionSec = 10 })},
		step{np: np(func(n *music.NowPlaying) { n.PositionSec = 12 })},
		step{np: np(func(n *music.NowPlaying) { n.PositionSec = 14 })},
		step{np: np(func(n *music.NowPlaying) { n.PositionSec = 16 })},
		step{np: np(func(n *music.NowPlaying) { n.PositionSec = 18 })},
	)
	for range 5 {
		steady.tick(t)
	}
	if len(steady.submitted) != 1 {
		t.Fatalf("steady playback: %d submissions, want 1", len(steady.submitted))
	}

	looped := newRig(
		step{np: np(func(n *music.NowPlaying) { n.DurationSec, n.PositionSec = 2, 0 })},
		step{np: np(func(n *music.NowPlaying) { n.DurationSec, n.PositionSec = 2, 0 })},
		step{np: np(func(n *music.NowPlaying) { n.DurationSec, n.PositionSec = 2, 0 })},
	)
	looped.tick(t)
	looped.tick(t)
	looped.tick(t)
	if len(looped.submitted) != 2 {
		t.Fatalf("two-second loop: %d submissions, want 2", len(looped.submitted))
	}

	radio := newRig(
		step{np: np(func(n *music.NowPlaying) { n.DurationSec, n.PositionSec = 0, 0 })},
		step{np: np(func(n *music.NowPlaying) { n.DurationSec, n.PositionSec = 0, 0 })},
		step{np: np(func(n *music.NowPlaying) { n.DurationSec, n.PositionSec = 0, 0 })},
	)
	radio.tick(t)
	radio.tick(t)
	radio.tick(t)
	if len(radio.submitted) != 1 || radio.submitted[0].EndTimestamp != 0 {
		t.Fatalf("live radio: %+v", radio.submitted)
	}
}

func TestTickRepublishesWhenDurationArrives(t *testing.T) {
	r := newRig(
		step{np: np(func(n *music.NowPlaying) { n.DurationSec, n.PositionSec = 0, 10 })},
		step{np: np(func(n *music.NowPlaying) { n.DurationSec, n.PositionSec = 180, 12 })},
	)
	r.tick(t)
	r.tick(t)
	if len(r.submitted) != 2 || r.submitted[0].EndTimestamp != 0 || r.submitted[1].EndTimestamp == 0 {
		t.Fatalf("submitted %+v", r.submitted)
	}
}

func TestTickSearchesWithTheAlbumArtistAndSkipsNonMusic(t *testing.T) {
	comp := newRig(step{np: np(func(n *music.NowPlaying) {
		n.Title = "Lost"
		n.Artist = "Frank Ocean"
		n.AlbumArtist = "Various Artists"
		n.Album = "Now 50"
	})})
	comp.tick(t)
	if comp.art.artist != "Various Artists" || comp.art.album != "Now 50" || comp.submitted[0].State != "Frank Ocean" {
		t.Fatalf("artist %q album %q state %q", comp.art.artist, comp.art.album, comp.submitted[0].State)
	}

	feat := newRig(step{np: np(func(n *music.NowPlaying) {
		n.Artist = "Kendrick Lamar feat. SZA"
		n.AlbumArtist = "Kendrick Lamar"
		n.Album = "GNX"
	})})
	feat.tick(t)
	if feat.art.artist != "Kendrick Lamar" || feat.submitted[0].State != "Kendrick Lamar feat. SZA" {
		t.Fatalf("artist %q state %q", feat.art.artist, feat.submitted[0].State)
	}

	pod := newRig(step{np: np(func(n *music.NowPlaying) { n.MediaKind = "podcast" })})
	pod.tick(t)
	if pod.art.calls != 0 || len(pod.submitted) != 1 {
		t.Fatalf("podcast calls %d submissions %d", pod.art.calls, len(pod.submitted))
	}

	video := newRig(step{np: np(func(n *music.NowPlaying) { n.MediaKind = "music video" })})
	video.tick(t)
	if video.art.calls != 1 {
		t.Fatalf("music video calls %d, want 1", video.art.calls)
	}
}

func TestAppleScriptFailureDoesNotClearPresence(t *testing.T) {
	playing := strings.Join([]string{"playing", "ID1", "Song", "Artist", "Album", "200", "10"}, music.FieldSep)
	advanced := strings.Join([]string{"playing", "ID1", "Song", "Artist", "Album", "200", "14"}, music.FieldSep)
	failures := []struct {
		name string
		out  string
		err  error
	}{
		{"timeout", "", errors.New("osascript timed out after 4s")},
		{"unavailable", music.Unavailable, nil},
		{"garbage", "not a track", nil},
	}
	for _, f := range failures {
		t.Run(f.name, func(t *testing.T) {
			var n int
			src := music.NewAppleScriptSource(func(context.Context, string, time.Duration) (string, error) {
				n++
				switch n {
				case 1:
					return playing, nil
				case 2:
					return f.out, f.err
				default:
					return advanced, nil
				}
			})
			var submitted []*discord.Activity
			now := time.UnixMilli(1_700_000_000_000)
			loop := &Loop{
				Source:  src,
				Artwork: &art{},
				Submit:  func(a *discord.Activity) { submitted = append(submitted, a) },
				Now:     func() time.Time { return now },
			}
			for range 3 {
				if err := loop.Tick(context.Background()); err != nil {
					t.Fatal(err)
				}
				now = now.Add(2 * time.Second)
			}
			if len(submitted) != 1 || submitted[0] == nil {
				t.Fatalf("submitted %+v; a failed poll must not clear the song", submitted)
			}
		})
	}

	var n int
	src := music.NewAppleScriptSource(func(context.Context, string, time.Duration) (string, error) {
		n++
		if n == 1 {
			return playing, nil
		}
		return music.Stopped, nil
	})
	var submitted []*discord.Activity
	loop := &Loop{
		Source:  src,
		Artwork: &art{},
		Submit:  func(a *discord.Activity) { submitted = append(submitted, a) },
	}
	loop.Tick(context.Background())
	loop.Tick(context.Background())
	if len(submitted) != 2 || submitted[1] != nil {
		t.Fatalf("a real stop must still clear, got %+v", submitted)
	}
}

func TestALongStretchOfFailedPollsClearsPresence(t *testing.T) {
	var n int
	src := music.NewAppleScriptSource(func(context.Context, string, time.Duration) (string, error) {
		n++
		if n == 1 {
			return strings.Join([]string{"playing", "ID1", "Song", "Artist", "Album", "200", "10"}, music.FieldSep), nil
		}
		return music.Unavailable, nil
	})
	var submitted []*discord.Activity
	now := time.UnixMilli(1_700_000_000_000)
	loop := &Loop{
		Source:  src,
		Artwork: &art{},
		Submit:  func(a *discord.Activity) { submitted = append(submitted, a) },
		Now:     func() time.Time { return now },
	}
	if err := loop.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Second)
	if err := loop.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(submitted) != 1 {
		t.Fatalf("a short failure cleared the song: %+v", submitted)
	}
	now = now.Add(maxUnconfirmed + time.Second)
	if err := loop.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(submitted) != 2 || submitted[1] != nil {
		t.Fatalf("submitted %+v, want a clear once the song has been unconfirmed too long", submitted)
	}
}

// Cover search runs inside the poll. Run does not start the next sample
// until Tick returns, so a slow catalogue walk postpones every later update.
func TestCoverLookupHoldsTheNextPoll(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{})
	var reads atomic.Int32
	loop := &Loop{
		Source: sourceFunc(func() (*music.NowPlaying, error) {
			reads.Add(1)
			return np(nil), nil
		}),
		Artwork: resolveFunc(func() string {
			close(entered)
			<-release
			return "https://art"
		}),
		Submit: func(*discord.Activity) {},
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := loop.Tick(context.Background()); err != nil {
			t.Errorf("tick: %v", err)
		}
	}()
	<-entered
	if got := reads.Load(); got != 1 {
		t.Fatalf("reads while a cover lookup was in flight: %d, want 1", got)
	}
	close(release)
	<-done
}

type sourceFunc func() (*music.NowPlaying, error)

func (f sourceFunc) Read(context.Context) (*music.NowPlaying, error) { return f() }

type resolveFunc func() string

func (f resolveFunc) Resolve(context.Context, string, string, string) string { return f() }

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
