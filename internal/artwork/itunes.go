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
// match. The search API is fuzzy and often leaves the right album out of an
// album search altogether, so it tries up to three queries, most reliable
// first, and stops at the first verified match:
//
//  1. albums matching "artist album"
//  2. songs matching "artist title album" (a song result carries its album cover)
//  3. songs matching "artist album"
//
// A transport failure, a non-200 status or an unreadable body is an error,
// so callers can tell "no such album" from "could not ask".
func (c ITunes) Lookup(ctx context.Context, artist, album, title string) (string, error) {
	if strings.TrimSpace(artist) == "" || strings.TrimSpace(album) == "" {
		return "", nil
	}
	queries := []struct{ term, entity string }{{artist + " " + album, "album"}}
	if strings.TrimSpace(title) != "" {
		queries = append(queries, struct{ term, entity string }{artist + " " + title + " " + album, "song"})
	}
	queries = append(queries, struct{ term, entity string }{artist + " " + album, "song"})
	for _, q := range queries {
		url, err := c.search(ctx, artist, album, q.term, q.entity)
		if url != "" || err != nil {
			return url, err
		}
	}
	return "", nil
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
