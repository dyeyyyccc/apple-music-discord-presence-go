package artwork

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNormalizeForMatch(t *testing.T) {
	cases := map[string]string{
		"Hello, World!": "helloworld",
		"Beyoncé":       "beyonce",
		"Björk":         "bjork",
		"  A  B  ":      "ab",
		"!!!":           "",
	}
	for in, want := range cases {
		if got := NormalizeForMatch(in); got != want {
			t.Errorf("NormalizeForMatch(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLooseMatch(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"NIKI", "niki", true},
		{"NIKI", "88rising & NIKI", true}, // Music.app vs iTunes artist credit
		{"lowkey", "lowkey - Single", true},
		{"NIKI", "NICKI NICOLE", false}, // the near-miss a fuzzy search returns
		{"", "anything", false},
		{"!!!", "anything", false},
	}
	for _, c := range cases {
		if got := LooseMatch(c.a, c.b); got != c.want {
			t.Errorf("LooseMatch(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func art(id string) string {
	return "https://is1-ssl.mzstatic.com/image/thumb/" + id + "/100x100bb.jpg"
}

// Real response order for term=NIKI Nicole&entity=album&limit=10.
var nikiResults = []Result{
	{0, "NICKI NICOLE", "Ojos Verdes - Single", art("a")},
	{0, "Peso Pluma & NICKI NICOLE", "Por las Noches (Remix) - Single", art("b")},
	{0, "Bizarrap & NICKI NICOLE", "Nicki Nicole: Bzrp Music Sessions, Vol. 13 - Single", art("c")},
	{0, "NIKI", "lowkey - Single", art("d")},
	{0, "NIKI", "wanna take this downtown? - EP", art("e")},
	{0, "Los Ángeles Azules & NICKI NICOLE", "Otra Noche - Single", art("f")},
	{0, "NIKI", "Nicole", art("CORRECT")},
	{0, "Rochy RD, Myke Towers & NICKI NICOLE", "Ella No Es Tuya (Remix) - Single", art("h")},
}

func TestPickArtwork(t *testing.T) {
	const thumb = "https://is1-ssl.mzstatic.com/image/thumb/"
	cases := []struct {
		name, artist, album string
		results             []Result
		want                string
	}{
		{"skips the fuzzy top hit, upgrades to 512", "NIKI", "Nicole", nikiResults, thumb + "CORRECT/512x512bb.jpg"},
		{"no result matches both", "Radiohead", "Kid A", nikiResults, ""},
		{"album matches but artist does not", "Radiohead", "Nicole", nikiResults, ""},
		// The documented cost of substring matching: "nicole" sits inside a
		// longer title by the same artist. Pinned so the looseness is visible.
		{"same-artist near-album hit", "NICKI NICOLE", "Nicole", nikiResults, thumb + "c/512x512bb.jpg"},
		{"results missing fields", "NIKI", "Nicole", []Result{
			{ArtistName: "NIKI", CollectionName: "Nicole"},
			{CollectionName: "Nicole", ArtworkURL100: art("x")},
			{ArtistName: "NIKI", ArtworkURL100: art("y")},
		}, ""},
		{"empty list", "NIKI", "Nicole", nil, ""},
	}
	for _, c := range cases {
		if got := PickArtwork(c.artist, c.album, c.results); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func server(t *testing.T, h http.HandlerFunc) ITunes {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return ITunes{HTTP: srv.Client(), BaseURL: srv.URL + "/search", LookupURL: srv.URL + "/lookup"}
}

func TestLookupQueriesTheSearchEndpoint(t *testing.T) {
	var got *http.Request
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		got = r
		w.Write([]byte(`{"results":[{"artistName":"NIKI","collectionName":"Nicole","artworkUrl100":"https://x/100x100bb.jpg"}]}`))
	})
	url, err := c.Lookup(context.Background(), "NIKI", "Nicole", "Song")
	if err != nil || url != "https://x/512x512bb.jpg" {
		t.Fatalf("got %q, %v", url, err)
	}
	q := got.URL.Query()
	if q.Get("term") != "NIKI Nicole" || q.Get("entity") != "album" || q.Get("limit") != "10" {
		t.Errorf("query was %v", q)
	}
	if got.Header.Get("Accept") != "application/json" {
		t.Errorf("accept header was %q", got.Header.Get("Accept"))
	}
}

func TestLookupSkipsTheRequestWhenArtistOrAlbumIsBlank(t *testing.T) {
	var calls atomic.Int32
	c := server(t, func(http.ResponseWriter, *http.Request) { calls.Add(1) })
	for _, in := range [][2]string{{"", "Nicole"}, {"NIKI", ""}, {"  ", "Nicole"}} {
		if url, err := c.Lookup(context.Background(), in[0], in[1], "Song"); url != "" || err != nil {
			t.Errorf("%q: got %q, %v", in, url, err)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("made %d requests", calls.Load())
	}
}

func TestLookupReportsFailuresAsErrors(t *testing.T) {
	cases := map[string]http.HandlerFunc{
		"non-OK status": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) },
		"not JSON":      func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("<html>")) },
		"wrong shape":   func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(`{"results":"nope"}`)) },
	}
	for name, h := range cases {
		if url, err := server(t, h).Lookup(context.Background(), "NIKI", "Nicole", "Song"); err == nil || url != "" {
			t.Errorf("%s: got %q, %v", name, url, err)
		}
	}
	dead := ITunes{BaseURL: "http://127.0.0.1:1"}
	if _, err := dead.Lookup(context.Background(), "NIKI", "Nicole", "Song"); err == nil {
		t.Error("unreachable host: want an error")
	}
}

// Some albums never show up in an album search (Brent Faiyaz's "Sonder Son"
// is one), but their tracks do, and a song result carries the album cover.
func TestLookupFallsBackToASongSearch(t *testing.T) {
	var queries []string
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		queries = append(queries, q.Get("entity")+":"+q.Get("term"))
		if q.Get("entity") == "song" {
			w.Write([]byte(`{"results":[
				{"artistName":"Brent Faiyaz","trackName":"MERCEDES","collectionName":"MERCEDES - Single","artworkUrl100":"https://x/wrong/100x100bb.jpg"},
				{"artistName":"Brent Faiyaz","trackName":"Needed","collectionName":"Sonder Son","artworkUrl100":"https://x/right/100x100bb.jpg"}]}`))
			return
		}
		w.Write([]byte(`{"results":[{"artistName":"Brent Faiyaz","collectionName":"Icon","artworkUrl100":"https://x/icon/100x100bb.jpg"}]}`))
	})
	url, err := c.Lookup(context.Background(), "Brent Faiyaz", "Sonder Son", "Needed")
	if err != nil || url != "https://x/right/512x512bb.jpg" {
		t.Fatalf("got %q, %v", url, err)
	}
	if want := []string{"album:Brent Faiyaz Sonder Son", "song:Brent Faiyaz Needed Sonder Son"}; !slices.Equal(queries, want) {
		t.Fatalf("queries were %q, want %q", queries, want)
	}
}

func TestLookupTriesEveryQueryBeforeGivingUp(t *testing.T) {
	var queries []string
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		queries = append(queries, q.Get("entity")+":"+q.Get("term"))
		w.Write([]byte(`{"results":[]}`))
	})
	if url, err := c.Lookup(context.Background(), "Frank Ocean", "channel ORANGE", "Lost"); url != "" || err != nil {
		t.Fatalf("got %q, %v", url, err)
	}
	want := []string{"album:Frank Ocean channel ORANGE", "song:Frank Ocean Lost channel ORANGE", "song:Frank Ocean channel ORANGE", "musicArtist:Frank Ocean"}
	if !slices.Equal(queries, want) {
		t.Fatalf("queries were %q, want %q", queries, want)
	}
}

// Searches never rank some releases, for example a single by one of eight
// artists called "Sonder". The artist's own album list still has it.
func TestLookupFallsBackToTheArtistCatalogue(t *testing.T) {
	var lookups []string
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/lookup":
			lookups = append(lookups, q.Get("id"))
			if q.Get("id") == "222" {
				w.Write([]byte(`{"results":[
					{"wrapperType":"artist","artistId":222,"artistName":"Sonder"},
					{"wrapperType":"collection","artistId":222,"artistName":"Sonder","collectionName":"What You Heard - Single","artworkUrl100":"https://x/heard/100x100bb.jpg"}]}`))
				return
			}
			w.Write([]byte(`{"results":[{"artistId":111,"artistName":"Sonder","collectionName":"Live Drunk - EP","artworkUrl100":"https://x/other/100x100bb.jpg"}]}`))
		case q.Get("entity") == "musicArtist":
			w.Write([]byte(`{"results":[
				{"artistId":111,"artistName":"Sonder"},
				{"artistId":999,"artistName":"Brent Faiyaz"},
				{"artistId":222,"artistName":"Sonder"}]}`))
		default:
			w.Write([]byte(`{"results":[{"artistName":"Amy Grant","collectionName":"What You Heard - Single","artworkUrl100":"https://x/amy/100x100bb.jpg"}]}`))
		}
	})
	url, err := c.Lookup(context.Background(), "Sonder", "What You Heard - Single", "What You Heard")
	if err != nil || url != "https://x/heard/512x512bb.jpg" {
		t.Fatalf("got %q, %v", url, err)
	}
	if !slices.Equal(lookups, []string{"111", "222"}) {
		t.Fatalf("looked up artists %q; want only the two named Sonder, in order", lookups)
	}
}

func TestLookupSkipsTheSongSearchWhenTheAlbumSearchMatches(t *testing.T) {
	var calls atomic.Int32
	c := server(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Write([]byte(`{"results":[{"artistName":"NIKI","collectionName":"Nicole","artworkUrl100":"https://x/100x100bb.jpg"}]}`))
	})
	if url, _ := c.Lookup(context.Background(), "NIKI", "Nicole", "Oceans & Engines"); url == "" || calls.Load() != 1 {
		t.Fatalf("url %q after %d requests", url, calls.Load())
	}
}

func TestLookupReturnsEmptyWhenResultsAreAbsent(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(`{}`)) })
	if url, err := c.Lookup(context.Background(), "NIKI", "Nicole", "Song"); url != "" || err != nil {
		t.Fatalf("got %q, %v", url, err)
	}
}

type counter struct {
	calls atomic.Int32
	url   string
	err   error
}

func (c *counter) lookup(context.Context, string, string, string) (string, error) {
	c.calls.Add(1)
	return c.url, c.err
}

func TestProviderCachesHitsAcrossSpellings(t *testing.T) {
	c := &counter{url: "https://art"}
	p := NewProvider(c.lookup, 0, nil)
	ctx := context.Background()
	for _, in := range [][2]string{{"Beyoncé", "Lemonade"}, {"Beyoncé", "Lemonade"}, {"BEYONCE", "lemonade!"}} {
		if got := p.Resolve(ctx, in[0], in[1], "Song"); got != "https://art" {
			t.Fatalf("%q: got %q", in, got)
		}
	}
	if c.calls.Load() != 1 {
		t.Fatalf("lookups: %d, want 1", c.calls.Load())
	}
}

func TestProviderCachesMisses(t *testing.T) {
	c := &counter{}
	p := NewProvider(c.lookup, 0, nil)
	p.Resolve(context.Background(), "A", "B", "Song")
	p.Resolve(context.Background(), "A", "B", "Song")
	if c.calls.Load() != 1 {
		t.Fatalf("lookups: %d, want 1", c.calls.Load())
	}
}

func TestProviderRequeriesAfterTheTTL(t *testing.T) {
	c := &counter{url: "u"}
	now := time.Unix(1_700_000_000, 0)
	p := NewProvider(c.lookup, time.Minute, func() time.Time { return now })
	p.Resolve(context.Background(), "A", "B", "Song")
	now = now.Add(59 * time.Second)
	p.Resolve(context.Background(), "A", "B", "Song")
	if c.calls.Load() != 1 {
		t.Fatalf("before expiry: %d lookups", c.calls.Load())
	}
	now = now.Add(2 * time.Second)
	p.Resolve(context.Background(), "A", "B", "Song")
	if c.calls.Load() != 2 {
		t.Fatalf("after expiry: %d lookups", c.calls.Load())
	}
}

func TestProviderKeepsDistinctAlbumsApart(t *testing.T) {
	p := NewProvider(func(_ context.Context, _, album, _ string) (string, error) { return "art:" + album, nil }, 0, nil)
	if a, b := p.Resolve(context.Background(), "X", "One", "Song"), p.Resolve(context.Background(), "X", "Two", "Song"); a != "art:One" || b != "art:Two" {
		t.Fatalf("got %q and %q", a, b)
	}
}

func TestProviderCollapsesConcurrentRequests(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	p := NewProvider(func(context.Context, string, string, string) (string, error) {
		calls.Add(1)
		<-release
		return "u", nil
	}, 0, nil)
	var wg sync.WaitGroup
	results := make([]string, 8)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = p.Resolve(context.Background(), "A", "B", "Song")
		}()
	}
	for calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond) // let the rest queue behind the first
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("lookups: %d, want 1", calls.Load())
	}
	for i, r := range results {
		if r != "u" {
			t.Errorf("caller %d got %q", i, r)
		}
	}
}

func TestProviderDoesNotCacheAFailedLookup(t *testing.T) {
	c := &counter{err: errors.New("network down")}
	p := NewProvider(c.lookup, 0, nil)
	if got := p.Resolve(context.Background(), "A", "B", "Song"); got != "" {
		t.Fatalf("got %q", got)
	}
	c.err, c.url = nil, "recovered"
	if got := p.Resolve(context.Background(), "A", "B", "Song"); got != "recovered" {
		t.Fatalf("got %q after recovery", got)
	}
}
