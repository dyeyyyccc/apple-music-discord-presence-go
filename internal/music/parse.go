// Package music reads the now-playing track from Music.app.
package music

import (
	"math"
	"strconv"
	"strings"
)

// State is the player state the presence cares about.
type State string

const (
	Playing State = "playing"
	Paused  State = "paused"
)

// NowPlaying is one observation of Music.app. A nil *NowPlaying means nothing
// is playing (stopped, or the app is not running).
type NowPlaying struct {
	PersistentID string
	Title        string
	Artist       string
	Album        string
	DurationSec  float64
	PositionSec  float64
	State        State
	// AlbumArtist is the track's album artist when the script reports one.
	// Compilations use it ("Various Artists") while Artist stays the track
	// artist shown on the profile.
	AlbumArtist string
	// MediaKind is Music.app's media kind ("song", "podcast", …) or "".
	MediaKind string
}

// ParseNowPlaying turns the script's output into a sample. It returns nil for
// the idle sentinels and for anything it cannot parse with confidence: a
// wrong field count must never be misread as a track.
func ParseNowPlaying(raw string) *NowPlaying {
	s := strings.TrimSpace(raw)
	if s == "" || s == Stopped || s == NotRunning {
		return nil
	}
	f := strings.Split(s, FieldSep)
	// Seven fields is the original row. Nine adds album artist and media kind.
	if len(f) != 7 && len(f) != 9 {
		return nil
	}
	state, ok := parseState(f[0])
	if !ok {
		return nil
	}
	dur, ok := parseSeconds(f[5])
	if !ok {
		return nil
	}
	pos, ok := parseSeconds(f[6])
	if !ok {
		return nil
	}
	np := &NowPlaying{
		PersistentID: text(f[1]),
		Title:        text(f[2]),
		Artist:       text(f[3]),
		Album:        text(f[4]),
		DurationSec:  dur,
		PositionSec:  pos,
		State:        state,
	}
	if len(f) == 9 {
		np.AlbumArtist = text(f[7])
		np.MediaKind = text(f[8])
	}
	return np
}

// ArtworkArtist is the name to search the catalogue with. The album artist
// is the compilation or primary credit ("Various Artists", the artist
// without a featured guest). The track artist is the fallback, and is what
// the profile shows.
func (n NowPlaying) ArtworkArtist() string {
	if s := strings.TrimSpace(n.AlbumArtist); s != "" {
		return s
	}
	return n.Artist
}

// ShowsCatalogArtwork reports whether a media kind is a song-like item whose
// cover may exist in the music catalogue. Podcasts, videos and audiobooks
// are skipped so a fuzzy music hit cannot attach the wrong cover. An empty
// kind (older rows, or a property Music did not report) still looks up.
func ShowsCatalogArtwork(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "podcast", "itunes u", "movie", "tv show", "audiobook",
		"ringtone", "home video", "voice memo", "book":
		return false
	default:
		return true
	}
}

func parseState(s string) (State, bool) {
	switch s {
	case "playing", "fast forwarding", "rewinding":
		return Playing, true
	case "paused":
		return Paused, true
	}
	return "", false
}

// parseSeconds accepts "", AppleScript's literal "missing value" (both mean
// unknown, so 0) and a comma decimal separator from non-English locales.
func parseSeconds(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" || s == MissingValue {
		return 0, true
	}
	n, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, false
	}
	return math.Max(0, n), true
}

func text(s string) string {
	if s == MissingValue {
		return ""
	}
	return s
}
