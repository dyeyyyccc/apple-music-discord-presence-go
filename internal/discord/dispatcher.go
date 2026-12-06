package discord

import (
	"sync"
	"time"
)

// DefaultMinInterval matches Discord's presence rate limit of roughly five
// updates per twenty seconds, with headroom.
const DefaultMinInterval = 15 * time.Second

// Dispatcher rate-limits sends. However fast values are submitted, send is
// called at most once per interval, never concurrently, and always ends on
// the newest value: intermediate states are dropped, the final one is not.
type Dispatcher[T any] struct {
	send        func(T)
	minInterval time.Duration

	mu         sync.Mutex
	idle       *sync.Cond // signalled when a send finishes
	pending    T
	hasPending bool
	sending    bool
	stopped    bool
	timer      *time.Timer
	lastSentAt time.Time
}

// NewDispatcher wraps send. A zero minInterval means DefaultMinInterval.
func NewDispatcher[T any](send func(T), minInterval time.Duration) *Dispatcher[T] {
	if minInterval == 0 {
		minInterval = DefaultMinInterval
	}
	d := &Dispatcher[T]{send: send, minInterval: minInterval}
	d.idle = sync.NewCond(&d.mu)
	return d
}

// Submit replaces whatever is waiting with v and sends it when allowed.
func (d *Dispatcher[T]) Submit(v T) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopped {
		return
	}
	d.pending, d.hasPending = v, true
	d.schedule()
}

// schedule arranges the next send. Callers hold d.mu.
func (d *Dispatcher[T]) schedule() {
	if d.stopped || d.sending || d.timer != nil || !d.hasPending {
		return
	}
	wait := d.minInterval - time.Since(d.lastSentAt)
	if d.lastSentAt.IsZero() || wait <= 0 {
		d.startSend()
		return
	}
	var t *time.Timer
	t = time.AfterFunc(wait, func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.timer != t {
			return // cancelled or superseded after it fired
		}
		d.timer = nil
		if !d.stopped && !d.sending && d.hasPending {
			d.startSend()
		}
	})
	d.timer = t
}

// startSend hands the pending value to send on its own goroutine. Callers
// hold d.mu and have checked that nothing is in flight.
func (d *Dispatcher[T]) startSend() {
	var zero T
	v := d.pending
	d.pending, d.hasPending = zero, false
	d.sending = true
	d.lastSentAt = time.Now()
	go func() {
		d.send(v)
		d.mu.Lock()
		defer d.mu.Unlock()
		d.sending = false
		d.idle.Broadcast()
		d.schedule()
	}()
}

func (d *Dispatcher[T]) cancelTimer() {
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
}

// FlushNow sends anything pending immediately, ignoring the interval, and
// returns once nothing is waiting or in flight. Used at shutdown and for
// --once.
func (d *Dispatcher[T]) FlushNow() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for {
		for d.sending {
			d.idle.Wait()
		}
		if d.stopped || !d.hasPending {
			return
		}
		d.cancelTimer()
		d.startSend()
	}
}

// Drain waits for a send already in flight. It does not send pending work.
func (d *Dispatcher[T]) Drain() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for d.sending {
		d.idle.Wait()
	}
}

// Stop discards pending work and cancels the timer. A send already in
// flight finishes; use Drain to wait for it.
func (d *Dispatcher[T]) Stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	var zero T
	d.stopped = true
	d.pending, d.hasPending = zero, false
	d.cancelTimer()
}
