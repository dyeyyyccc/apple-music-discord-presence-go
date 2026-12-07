package music

import (
	"math"
	"strings"
	"testing"
)

func row(f ...string) string { return strings.Join(f, FieldSep) }

func TestParsesARealPlayingRow(t *testing.T) {
	got := ParseNowPlaying(row("playing", "48E64B0428B5C5B7", "Oceans & Engines", "NIKI", "Nicole",
		"336.046997070312", "207.643005371094"))
	want := NowPlaying{
		PersistentID: "48E64B0428B5C5B7", Title: "Oceans & Engines", Artist: "NIKI", Album: "Nicole",
		DurationSec: 336.046997070312, PositionSec: 207.643005371094, State: Playing,
	}
	if got == nil || *got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestToleratesTrailingNewline(t *testing.T) {
	np := ParseNowPlaying(row("paused", "ID", "T", "A", "Al", "10", "1") + "\n")
	if np == nil || np.State != Paused {
		t.Fatalf("got %+v", np)
	}
}

func TestCollapsesScrubbingStatesToPlaying(t *testing.T) {
	for _, s := range []string{"fast forwarding", "rewinding"} {
		np := ParseNowPlaying(row(s, "ID", "T", "A", "Al", "10", "1"))
		if np == nil || np.State != Playing {
			t.Errorf("%s: got %+v", s, np)
		}
	}
}

func TestReturnsNilForUnparseableInput(t *testing.T) {
	cases := map[string]string{
		"stopped":         "STOPPED",
		"not running":     "NOT_RUNNING",
		"blank":           "   ",
		"too few fields":  row("playing", "ID", "T", "A"),
		"too many fields": row("playing", "ID", "T", "A", "Al", "10", "1", "extra"),
		"unknown state":   row("teleporting", "ID", "T", "A", "Al", "10", "1"),
		"bad duration":    row("playing", "ID", "T", "A", "Al", "abc", "1"),
		"NaN position":    row("playing", "ID", "T", "A", "Al", "10", "NaN"),
		"infinite":        row("playing", "ID", "T", "A", "Al", "Inf", "1"),
	}
	for name, raw := range cases {
		if np := ParseNowPlaying(raw); np != nil {
			t.Errorf("%s: got %+v, want nil", name, np)
		}
	}
}

// Live radio streams report duration 0 and no album.
func TestAcceptsZeroDurationAndEmptyAlbum(t *testing.T) {
	got := ParseNowPlaying(row("playing", "", "Some Stream", "Some Station", "", "0", "0"))
	want := NowPlaying{Title: "Some Stream", Artist: "Some Station", State: Playing}
	if got == nil || *got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestClampsNegativeNumbersToZero(t *testing.T) {
	np := ParseNowPlaying(row("playing", "ID", "T", "A", "Al", "-5", "-2"))
	if np == nil || np.DurationSec != 0 || np.PositionSec != 0 {
		t.Fatalf("got %+v", np)
	}
}

// AppleScript returns the literal string "missing value" for an unset
// property. That must not discard the track.
func TestMissingValueNumbersMeanUnknown(t *testing.T) {
	np := ParseNowPlaying(row("playing", "ID", "T", "A", "Al", "missing value", "10"))
	if np == nil || np.DurationSec != 0 || np.PositionSec != 10 {
		t.Fatalf("duration: got %+v", np)
	}
	np = ParseNowPlaying(row("playing", "ID", "T", "A", "Al", "100", "missing value"))
	if np == nil || np.PositionSec != 0 {
		t.Fatalf("position: got %+v", np)
	}
}

func TestBlanksMissingValueTextFields(t *testing.T) {
	np := ParseNowPlaying(row("playing", "missing value", "T", "missing value", "missing value", "1", "0"))
	if np == nil || np.Artist != "" || np.Album != "" || np.PersistentID != "" {
		t.Fatalf("got %+v", np)
	}
}

func TestAcceptsCommaDecimalSeparator(t *testing.T) {
	np := ParseNowPlaying(row("playing", "ID", "T", "A", "Al", "336,046", "207,643"))
	if np == nil || math.Abs(np.DurationSec-336.046) > 1e-3 || math.Abs(np.PositionSec-207.643) > 1e-3 {
		t.Fatalf("got %+v", np)
	}
}

func TestParsesAlbumArtistAndMediaKind(t *testing.T) {
	got := ParseNowPlaying(row("playing", "ID", "Lost", "Frank Ocean", "Now 50", "200", "10", "Various Artists", "song"))
	if got == nil || got.Artist != "Frank Ocean" || got.AlbumArtist != "Various Artists" || got.MediaKind != "song" {
		t.Fatalf("got %+v", got)
	}
	if got.ArtworkArtist() != "Various Artists" {
		t.Fatalf("artwork artist %q", got.ArtworkArtist())
	}
	own := ParseNowPlaying(row("playing", "ID", "Lost", "Frank Ocean", "channel ORANGE", "200", "10", "", "music video"))
	if own == nil || own.ArtworkArtist() != "Frank Ocean" || !ShowsCatalogArtwork(own.MediaKind) {
		t.Fatalf("got %+v", own)
	}
}

func TestShowsCatalogArtworkSkipsNonMusic(t *testing.T) {
	for _, kind := range []string{"", "song", "music video", "SONG"} {
		if !ShowsCatalogArtwork(kind) {
			t.Errorf("%q should look up a cover", kind)
		}
	}
	for _, kind := range []string{"podcast", "Podcast", "iTunes U", "audiobook", "TV show", "movie"} {
		if ShowsCatalogArtwork(kind) {
			t.Errorf("%q should not look up a music cover", kind)
		}
	}
}

func TestKeepsSpacesAndAmpersandsInTitles(t *testing.T) {
	np := ParseNowPlaying(row("playing", "ID", "A & B  C", "X", "Y", "1", "0"))
	if np == nil || np.Title != "A & B  C" {
		t.Fatalf("got %+v", np)
	}
}
