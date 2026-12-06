package discord

import (
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// recorder collects sends. Tests run inside a synctest bubble, so time is
// virtual: time.Sleep advances the clock instantly and deterministically.
type recorder struct {
	mu   sync.Mutex
	sent []string
	slow time.Duration
}

func (r *recorder) send(v string) {
	if r.slow > 0 {
		time.Sleep(r.slow)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = append(r.sent, v)
}

func (r *recorder) expect(t *testing.T, want ...string) {
	t.Helper()
	synctest.Wait()
	r.mu.Lock()
	defer r.mu.Unlock()
	if !slices.Equal(r.sent, want) {
		t.Fatalf("sent %q, want %q", r.sent, want)
	}
}

const interval = 15 * time.Second

func TestDispatcherSendsTheFirstSubmissionImmediately(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &recorder{}
		d := NewDispatcher(r.send, interval)
		d.Submit("a")
		r.expect(t, "a")
	})
}

func TestDispatcherHoldsTheSecondUntilTheWindowOpens(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &recorder{}
		d := NewDispatcher(r.send, interval)
		d.Submit("a")
		d.Submit("b")
		time.Sleep(interval - time.Second)
		r.expect(t, "a")
		time.Sleep(time.Second)
		r.expect(t, "a", "b")
	})
}

func TestDispatcherCoalescesABurstToTheNewest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &recorder{}
		d := NewDispatcher(r.send, interval)
		d.Submit("a")
		for _, v := range []string{"b", "c", "d", "final"} {
			time.Sleep(time.Second)
			d.Submit(v)
		}
		time.Sleep(interval)
		r.expect(t, "a", "final")
		time.Sleep(10 * interval)
		r.expect(t, "a", "final") // and nothing more, ever
	})
}

func TestDispatcherDoesNotOverlapSlowSends(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		active, peak := 0, 0
		d := NewDispatcher(func(string) {
			mu.Lock()
			active++
			peak = max(peak, active)
			mu.Unlock()
			time.Sleep(3 * interval) // slower than the window
			mu.Lock()
			active--
			mu.Unlock()
		}, interval)
		for range 6 {
			d.Submit("x")
			time.Sleep(interval)
		}
		time.Sleep(10 * interval)
		synctest.Wait()
		if peak != 1 {
			t.Fatalf("%d sends overlapped", peak)
		}
	})
}

func TestDispatcherFlushNowBypassesTheWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &recorder{}
		d := NewDispatcher(r.send, interval)
		d.Submit("a")
		synctest.Wait()
		d.Submit("bye")
		start := time.Now()
		d.FlushNow()
		if time.Since(start) != 0 {
			t.Fatalf("FlushNow waited %v", time.Since(start))
		}
		r.expect(t, "a", "bye")
	})
}

func TestDispatcherFlushNowWaitsForASendInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &recorder{slow: 2 * time.Second}
		d := NewDispatcher(r.send, interval)
		d.Submit("a")
		synctest.Wait() // "a" is now in flight
		d.Submit("b")
		d.FlushNow()
		r.mu.Lock()
		defer r.mu.Unlock()
		if !slices.Equal(r.sent, []string{"a", "b"}) {
			t.Fatalf("FlushNow returned with %q sent", r.sent)
		}
	})
}

func TestDispatcherDrainWaitsWithoutSendingPendingWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &recorder{slow: 2 * time.Second}
		d := NewDispatcher(r.send, interval)
		d.Submit("a")
		synctest.Wait()
		d.Submit("b")
		d.Stop()
		d.Drain()
		r.expect(t, "a")
		time.Sleep(10 * interval)
		r.expect(t, "a") // Stop discarded "b" and cancelled the timer
	})
}

func TestDispatcherIgnoresSubmissionsAfterStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &recorder{}
		d := NewDispatcher(r.send, interval)
		d.Stop()
		d.Submit("late")
		d.FlushNow()
		r.expect(t)
	})
}
