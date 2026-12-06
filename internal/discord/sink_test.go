package discord

import (
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/logx"
)

func TestMain(m *testing.M) {
	logx.SetOutput(io.Discard)
	os.Exit(m.Run())
}

func TestBackoffDelay(t *testing.T) {
	mid := 0.5 // jitter factor 1.0
	for attempt, want := range map[int]time.Duration{
		0: time.Second, 1: 2 * time.Second, 2: 4 * time.Second, 3: 8 * time.Second,
		6: 60 * time.Second, 20: 60 * time.Second, -3: time.Second,
	} {
		if got := BackoffDelay(attempt, mid); got != want {
			t.Errorf("attempt %d: got %v, want %v", attempt, got, want)
		}
	}
	if lo, hi := BackoffDelay(0, 0), BackoffDelay(0, 0.999999); lo != 850*time.Millisecond || hi < 1149*time.Millisecond || hi > 1150*time.Millisecond {
		t.Errorf("jitter bounds: %v … %v", lo, hi)
	}
}

type fakeConn struct {
	sets    []Activity
	clears  int
	closes  int
	failSet error
}

func (c *fakeConn) SetActivity(a Activity) error {
	if c.failSet != nil {
		return c.failSet
	}
	c.sets = append(c.sets, a)
	return nil
}
func (c *fakeConn) ClearActivity() error { c.clears++; return nil }
func (c *fakeConn) Close() error         { c.closes++; return nil }

// harness is a sink with a fake clock and a dialer that hands out fakeConns.
type harness struct {
	*Sink
	now     time.Time
	conns   []*fakeConn
	dialErr error
}

func newHarness() *harness {
	h := &harness{now: time.Unix(1_700_000_000, 0)}
	h.Sink = NewSink(func() (Conn, error) {
		if h.dialErr != nil {
			return nil, h.dialErr
		}
		c := &fakeConn{}
		h.conns = append(h.conns, c)
		return c, nil
	}, SinkOptions{Now: func() time.Time { return h.now }, Random: func() float64 { return 0.5 }})
	return h
}

var song = Activity{Type: 2, Details: "Song", State: "Artist"}

func TestSinkLogsInOnceAndReusesTheConnection(t *testing.T) {
	h := newHarness()
	if !h.Set(song) || !h.Set(Activity{Details: "Next"}) {
		t.Fatal("writes should land")
	}
	if len(h.conns) != 1 || len(h.conns[0].sets) != 2 || h.conns[0].sets[0] != song {
		t.Fatalf("conns=%d sets=%+v", len(h.conns), h.conns[0].sets)
	}
}

func TestSinkClear(t *testing.T) {
	h := newHarness()
	if !h.Clear() || len(h.conns) != 0 {
		t.Fatal("clearing an unconnected sink must not connect")
	}
	h.Set(song)
	if !h.Clear() || h.conns[0].clears != 1 {
		t.Fatalf("clears = %d", h.conns[0].clears)
	}
}

func TestSinkDropsADeadConnectionAndBacksOff(t *testing.T) {
	h := newHarness()
	h.Set(song)
	h.conns[0].failSet = errors.New("EPIPE")
	if h.Set(song) {
		t.Fatal("a failed write must report false")
	}
	if h.conns[0].closes != 1 {
		t.Fatalf("dead connection closed %d times, want 1", h.conns[0].closes)
	}
	// Inside the 1s backoff window: no new dial.
	h.now = h.now.Add(900 * time.Millisecond)
	if h.Set(song) || len(h.conns) != 1 {
		t.Fatal("must not retry inside the backoff window")
	}
	// After it: a fresh connection.
	h.now = h.now.Add(200 * time.Millisecond)
	if !h.Set(song) || len(h.conns) != 2 || len(h.conns[1].sets) != 1 {
		t.Fatalf("expected a fresh connection, conns=%d", len(h.conns))
	}
}

func TestSinkSwallowsALoginFailureAndBacksOffExponentially(t *testing.T) {
	h := newHarness()
	h.dialErr = errors.New("ENOENT")
	if h.Set(song) {
		t.Fatal("want false when it cannot connect")
	}
	h.now = h.now.Add(1001 * time.Millisecond)
	h.Set(song) // second failure: next window is 2s
	h.dialErr = nil
	h.now = h.now.Add(1500 * time.Millisecond)
	if h.Set(song) {
		t.Fatal("still inside the doubled window")
	}
	h.now = h.now.Add(600 * time.Millisecond)
	if !h.Set(song) {
		t.Fatal("should connect once the window elapses")
	}
}

func TestSinkRepublishesAfterAReconnect(t *testing.T) {
	h := newHarness()
	h.ReconnectIfNeeded()
	if len(h.conns) != 0 {
		t.Fatal("nothing was ever published, so nothing to restore")
	}
	h.Set(song)
	h.conns[0].failSet = errors.New("ECONNRESET")
	h.Set(song)
	h.now = h.now.Add(2 * time.Second)
	h.ReconnectIfNeeded()
	if len(h.conns) != 2 || len(h.conns[1].sets) != 1 || h.conns[1].sets[0] != song {
		t.Fatalf("presence not restored: conns=%d", len(h.conns))
	}
	h.ReconnectIfNeeded()
	if len(h.conns[1].sets) != 1 {
		t.Fatal("a healthy connection must not be republished to")
	}
}

func TestSinkDoesNotResurrectAClearedPresence(t *testing.T) {
	h := newHarness()
	h.Set(song)
	h.conns[0].failSet = errors.New("EPIPE")
	h.Set(song)
	h.Clear()
	h.now = h.now.Add(2 * time.Second)
	h.ReconnectIfNeeded()
	if len(h.conns) != 1 {
		t.Fatal("reconnected after a clear")
	}
}

func TestSinkClose(t *testing.T) {
	h := newHarness()
	h.Set(song)
	h.Close()
	h.Close()
	if h.conns[0].closes != 1 {
		t.Fatalf("closed %d times, want 1", h.conns[0].closes)
	}
	if h.Set(song) || len(h.conns) != 1 {
		t.Fatal("updates after close must be ignored")
	}
}
