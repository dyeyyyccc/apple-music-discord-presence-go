package artwork

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// ITunesSearchURL is the public, unauthenticated search endpoint.
	ITunesSearchURL = "https://itunes.apple.com/search"
	// LookupTimeout bounds one search request.
	LookupTimeout = 5 * time.Second
)

// Result is the subset of an iTunes album or song result this package reads.
type Result struct {
	ArtistName     string `json:"artistName"`
	CollectionName string `json:"collectionName"`
	ArtworkURL100  string `json:"artworkUrl100"`
}

// PickArtwork returns the cover of the first result whose artist and album
// both loosely match, upgraded to 512x512, or "" when none does. The search
// is fuzzy, so its top hit is often a different artist; this is the check.
func PickArtwork(artist, album string, results []Result) string {
	for _, r := range results {
		if r.ArtistName == "" || r.CollectionName == "" || r.ArtworkURL100 == "" {
			continue
		}
		if LooseMatch(artist, r.ArtistName) && LooseMatch(album, r.CollectionName) {
			return strings.Replace(r.ArtworkURL100, "100x100bb", "512x512bb", 1)
		}
	}
	return ""
}

// ITunes looks album covers up over HTTP. The zero value is ready to use.
type ITunes struct {
	HTTP    *http.Client // defaults to http.DefaultClient
	BaseURL string       // defaults to ITunesSearchURL
}

// Lookup returns the cover URL, or "" when the catalogue has no confident
// match. It searches albums first; some albums never appear in an album
// search, so when that finds nothing and a track title is known it searches
// songs and takes the cover from a track on the same album. A transport
// failure, a non-200 status or an unreadable body is an error, so callers
// can tell "no such album" from "could not ask".
func (c ITunes) Lookup(ctx context.Context, artist, album, title string) (string, error) {
	if strings.TrimSpace(artist) == "" || strings.TrimSpace(album) == "" {
		return "", nil
	}
	url, err := c.search(ctx, artist, album, artist+" "+album, "album")
	if url != "" || err != nil || strings.TrimSpace(title) == "" {
		return url, err
	}
	return c.search(ctx, artist, album, artist+" "+title, "song")
}

func (c ITunes) search(ctx context.Context, artist, album, term, entity string) (string, error) {
	base := c.BaseURL
	if base == "" {
		base = ITunesSearchURL
	}
	q := url.Values{"term": {term}, "entity": {entity}, "limit": {"10"}}
	ctx, cancel := context.WithTimeout(ctx, LookupTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"?"+q.Encode(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("iTunes search failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("iTunes search returned %d", resp.StatusCode)
	}
	var body struct {
		Results []Result `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", fmt.Errorf("iTunes search failed: %w", err)
	}
	return PickArtwork(artist, album, body.Results), nil
}
