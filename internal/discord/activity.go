// Package discord publishes a Rich Presence activity to the local Discord
// client over its IPC socket.
package discord

import (
	"math"
	"strings"
	"unicode/utf8"

	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/music"
)

const (
	// MaxFieldLength is Discord's limit for the text fields of an activity.
	MaxFieldLength = 128
	// ActivityTypeListening renders as "Listening to …".
	ActivityTypeListening = 2
)

// Activity is the presence payload. Empty strings and zero timestamps mean
// "leave the field out".
type Activity struct {
	Type           int
	Details        string
	State          string
	LargeImageKey  string
	LargeImageText string
	SmallImageText string
	StartTimestamp int64 // Unix milliseconds
	EndTimestamp   int64 // Unix milliseconds
}

// FitField truncates s to max characters, ending in an ellipsis when cut.
// It counts code points, so an emoji is never split.
func FitField(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max-1]) + "…"
}

// PadField pads s to two characters: Discord rejects shorter values.
func PadField(s string) string {
	for utf8.RuneCountInString(s) < 2 {
		s += " "
	}
	return s
}

// BuildActivity maps one observation to a payload. nowMs is passed in rather
// than read from the clock so the timestamp arithmetic stays testable.
func BuildActivity(np music.NowPlaying, artworkURL string, nowMs int64) Activity {
	artist := strings.TrimSpace(np.Artist)
	if artist == "" {
		// A compilation track can have an empty track artist and still name
		// the album artist. Prefer that over "Unknown Artist".
		artist = strings.TrimSpace(np.AlbumArtist)
	}
	if artist == "" {
		artist = "Unknown Artist"
	}
	a := Activity{
		Type:          ActivityTypeListening,
		Details:       PadField(FitField(np.Title, MaxFieldLength)),
		State:         PadField(FitField(artist, MaxFieldLength)),
		LargeImageKey: artworkURL,
	}
	if album := FitField(np.Album, MaxFieldLength); utf8.RuneCountInString(album) >= 2 {
		// large_text is optional. One character is not: Discord rejects the
		// whole activity when an asset tooltip is shorter than 2, which would
		// hide the song. The title and artist are required, so those are padded.
		a.LargeImageText = album
	}
	switch {
	case np.DurationSec > 0:
		// A live stream has duration 0: no progress bar, no end point.
		a.StartTimestamp = int64(math.Round(float64(nowMs) - np.PositionSec*1000))
		a.EndTimestamp = int64(math.Round(float64(a.StartTimestamp) + np.DurationSec*1000))
	}
	return a
}
