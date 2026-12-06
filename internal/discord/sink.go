package discord

import (
	"math"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/logx"
)

const (
	InitialBackoff = time.Second
	MaxBackoff     = 60 * time.Second
)

// BackoffDelay is the wait before reconnect attempt number attempt (from 0):
// exponential, capped, with ±15% jitter. random is in [0, 1).
func BackoffDelay(attempt int, random float64) time.Duration {
	if attempt < 0 {
		attempt = 0
	}
	base := math.Min(float64(InitialBackoff)*math.Pow(2, float64(attempt)), float64(MaxBackoff))
	ms := math.Round(base * (0.85 + 0.3*random) / float64(time.Millisecond))
	return time.Duration(ms) * time.Millisecond
}

// Sink owns the Discord connection. Its methods never fail loudly: they
// report whether the write landed and reconnect with backoff on their own.
// It is safe for concurrent use.
type Sink struct {
	dial   Dialer
	now    func() time.Time
	random func() float64
	log    *logx.Logger

	mu            sync.Mutex
	conn          Conn
	last          *Activity
	attempt       int
	nextAttemptAt time.Time
	closed        bool
}

// SinkOptions are the injectable parts of a Sink; zero values use the real
// clock and random source.
type SinkOptions struct {
	Now    func() time.Time
	Random func() float64
}

// NewSink returns a sink that connects lazily, on the first Set.
func NewSink(dial Dialer, opts SinkOptions) *Sink {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Random == nil {
		opts.Random = rand.Float64
	}
	return &Sink{dial: dial, now: opts.Now, random: opts.Random, log: logx.New("discord")}
}

// Set publishes the activity and reports whether Discord accepted it.
func (s *Sink) Set(a Activity) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.last = &a
	conn := s.connect()
	if conn == nil {
		return false
	}
	if err := conn.SetActivity(a); err != nil {
		s.handleFailure(err)
		return false
	}
	return true
}

// Clear removes the presence. It does not connect just to clear, and it
// forgets the last activity so a later reconnect does not resurrect it.
func (s *Sink) Clear() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last = nil
	if s.closed || s.conn == nil {
		return true
	}
	if err := s.conn.ClearActivity(); err != nil {
		s.handleFailure(err)
		return false
	}
	return true
}

// ReconnectIfNeeded restores the last activity after the connection was
// lost, for example when Discord restarts mid-track. Without it the presence
// would stay blank until the next track change.
func (s *Sink) ReconnectIfNeeded() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.conn != nil || s.last == nil {
		return
	}
	conn := s.connect()
	if conn == nil {
		return
	}
	if err := conn.SetActivity(*s.last); err != nil {
		s.handleFailure(err)
		return
	}
	s.log.Info("restored presence after reconnect")
}

// Close drops the connection and makes every later call a no-op.
func (s *Sink) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.dropConnection()
}

func (s *Sink) connect() Conn {
	if s.conn != nil {
		return s.conn
	}
	if s.now().Before(s.nextAttemptAt) {
		s.log.Info("skipping Discord update: inside backoff window")
		return nil
	}
	conn, err := s.dial()
	if err != nil {
		s.scheduleRetry()
		s.log.Warn("Discord login failed: %v", err)
		return nil
	}
	s.attempt = 0
	s.conn = conn
	s.log.Info("connected to Discord")
	return conn
}

func (s *Sink) handleFailure(err error) {
	s.log.Warn("Discord write failed: %v", err)
	s.dropConnection()
	s.scheduleRetry()
}

func (s *Sink) scheduleRetry() {
	delay := BackoffDelay(s.attempt, s.random())
	s.attempt++
	s.nextAttemptAt = s.now().Add(delay)
	s.log.Info("retrying Discord in %dms", delay.Milliseconds())
}

func (s *Sink) dropConnection() {
	if conn := s.conn; conn != nil {
		s.conn = nil
		_ = conn.Close()
	}
}
