package artwork

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// ITunesSearchURL is the public, unauthenticated search endpoint.
	ITunesSearchURL = "https://itunes.apple.com/search"
	// ITunesLookupURL lists an artist's albums by artist ID.
	ITunesLookupURL = "https://itunes.apple.com/lookup"
	// LookupTimeout bounds one request.
	LookupTimeout = 5 * time.Second
	// maxArtistCatalogues caps how many same-named artists are listed in
	// the last fallback.
	maxArtistCatalogues = 5
)

// Result is the subset of an iTunes album or song result this package reads.
type Result struct {
	ArtistID       int64  `json:"artistId"`
	ArtistName     string `json:"artistName"`
	CollectionName string `json:"collectionName"`
	ArtworkURL100  string `json:"artworkUrl100"`
}

// PickArtwork returns the cover of the result whose artist and album best
// match, upgraded to 512x512, or "" when none does. The search is fuzzy, so
// its top hit is often a different artist or a deluxe edition of the same
// record; an exact name beats a name that merely contains the query.
func PickArtwork(artist, album string, results []Result) string {
	best, bestURL := 0, ""
	for _, r := range results {
		if r.ArtistName == "" || r.CollectionName == "" || r.ArtworkURL100 == "" {
			continue
		}
		ar, br := nameRank(artist, r.ArtistName), nameRank(album, r.CollectionName)
		if ar == 0 || br == 0 {
			continue
		}
		// Weight the album higher: the right record with a featured-artist
		// credit beats the right artist on a different edition.
		if score := ar + br*5; score > best {
			best = score
			bestURL = strings.Replace(r.ArtworkURL100, "100x100bb", "512x512bb", 1)
		}
	}
	return bestURL
}

// ITunes looks album covers up over HTTP. The zero value is ready to use.
type ITunes struct {
	HTTP      *http.Client // defaults to http.DefaultClient
	BaseURL   string       // search endpoint; defaults to ITunesSearchURL
	LookupURL string       // lookup endpoint; defaults to ITunesLookupURL
}

// Lookup returns the cover URL, or "" when the catalogue has no confident
// match. The search API is fuzzy and often leaves the right album out, so it
// tries these in order and stops at the first verified match:
//
//  1. albums matching "artist album"
//  2. songs matching "artist title album" (a song result carries its album cover)
//  3. songs matching "artist album"
//  4. the album list of each artist whose name equals artist (up to 5). This
//     finds releases the search never ranks, for example a single by an
//     artist who shares a name with others.
//
// A transport failure, a non-200 status or an unreadable body is an error,
// so callers can tell "no such album" from "could not ask".
func (c ITunes) Lookup(ctx context.Context, artist, album, title string) (string, error) {
	if strings.TrimSpace(artist) == "" || strings.TrimSpace(album) == "" {
		return "", nil
	}
	searches := []url.Values{{"term": {artist + " " + album}, "entity": {"album"}}}
	if strings.TrimSpace(title) != "" {
		searches = append(searches, url.Values{"term": {artist + " " + title + " " + album}, "entity": {"song"}})
	}
	searches = append(searches, url.Values{"term": {artist + " " + album}, "entity": {"song"}})
	for _, q := range searches {
		q.Set("limit", "10")
		results, err := c.get(ctx, c.searchURL(), q)
		if err != nil {
			return "", err
		}
		if url := PickArtwork(artist, album, results); url != "" {
			return url, nil
		}
	}
	return c.fromArtistCatalogues(ctx, artist, album)
}

func (c ITunes) fromArtistCatalogues(ctx context.Context, artist, album string) (string, error) {
	artists, err := c.get(ctx, c.searchURL(), url.Values{"term": {artist}, "entity": {"musicArtist"}, "limit": {"10"}})
	if err != nil {
		return "", err
	}
	tried := 0
	for _, a := range artists {
		if a.ArtistID == 0 || !SameCatalogueArtist(artist, a.ArtistName) {
			continue
		}
		if tried == maxArtistCatalogues {
			break
		}
		tried++
		albums, err := c.get(ctx, c.lookupURL(), url.Values{
			"id": {strconv.FormatInt(a.ArtistID, 10)}, "entity": {"album"}, "limit": {"200"},
		})
		if err != nil {
			return "", err
		}
		if url := PickArtwork(artist, album, albums); url != "" {
			return url, nil
		}
	}
	return "", nil
}

func (c ITunes) searchURL() string {
	if c.BaseURL != "" {
		return c.BaseURL
	}
	return ITunesSearchURL
}

func (c ITunes) lookupURL() string {
	if c.LookupURL != "" {
		return c.LookupURL
	}
	return ITunesLookupURL
}

// get fetches one page of results.
func (c ITunes) get(ctx context.Context, endpoint string, q url.Values) ([]Result, error) {
	ctx, cancel := context.WithTimeout(ctx, LookupTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("iTunes search failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("iTunes search returned %d", resp.StatusCode)
	}
	var body struct {
		Results []Result `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("iTunes search failed: %w", err)
	}
	return body.Results, nil
}
