package artwork

import (
	"context"
	"sync"
	"time"

	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/logx"
)

// DefaultTTL is how long a lookup result, hit or miss, is reused.
const DefaultTTL = 24 * time.Hour

// LookupFunc resolves a cover URL; "" with a nil error means "no match".
// title is a track on the album, used as a second way to find it.
type LookupFunc func(ctx context.Context, artist, album, title string) (string, error)

type entry struct {
	url     string
	expires time.Time
}

type call struct {
	done chan struct{}
	url  string
}

// Provider caches lookups per artist+album and collapses concurrent requests
// for the same key into one. A miss is cached like a hit, so an album that
// is not in the catalogue is not re-queried on every track change. A failed
// lookup is not cached: the next request tries again.
type Provider struct {
	lookup LookupFunc
	ttl    time.Duration
	now    func() time.Time
	log    *logx.Logger

	mu       sync.Mutex
	cache    map[string]entry
	inflight map[string]*call
}

// NewProvider wraps lookup. A zero ttl means DefaultTTL; a nil now means
// time.Now.
func NewProvider(lookup LookupFunc, ttl time.Duration, now func() time.Time) *Provider {
	if ttl == 0 {
		ttl = DefaultTTL
	}
	if now == nil {
		now = time.Now
	}
	return &Provider{
		lookup: lookup, ttl: ttl, now: now, log: logx.New("artwork"),
		cache: map[string]entry{}, inflight: map[string]*call{},
	}
}

// Resolve returns the cover URL for the album, or "" when there is none or
// it could not be looked up. It never fails. The cache is per album: title
// only helps the lookup.
func (p *Provider) Resolve(ctx context.Context, artist, album, title string) string {
	key := NormalizeForMatch(artist) + "\u001f" + NormalizeForMatch(album)

	p.mu.Lock()
	if e, ok := p.cache[key]; ok && p.now().Before(e.expires) {
		p.mu.Unlock()
		return e.url
	}
	if c, ok := p.inflight[key]; ok {
		p.mu.Unlock()
		select {
		case <-c.done:
			return c.url
		case <-ctx.Done():
			return ""
		}
	}
	c := &call{done: make(chan struct{})}
	p.inflight[key] = c
	p.mu.Unlock()

	url, err := p.lookup(ctx, artist, album, title)
	if err != nil {
		p.log.Warn("artwork lookup failed: %v", err)
		url = ""
	}

	p.mu.Lock()
	if err == nil {
		p.cache[key] = entry{url: url, expires: p.now().Add(p.ttl)}
	}
	delete(p.inflight, key)
	p.mu.Unlock()
	c.url = url
	close(c.done)
	return url
}
