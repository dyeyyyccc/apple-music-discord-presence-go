package discord

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/music"
)

const nowMs = 1_700_000_000_000

func track() music.NowPlaying {
	return music.NowPlaying{
		PersistentID: "ID1", Title: "Oceans & Engines", Artist: "NIKI", Album: "Nicole",
		DurationSec: 336, PositionSec: 100, State: music.Playing,
	}
}

func TestFitField(t *testing.T) {
	exact := strings.Repeat("a", 128)
	if FitField("Nicole", 128) != "Nicole" || FitField(exact, 128) != exact {
		t.Error("strings within the limit must be untouched")
	}
	for name, in := range map[string]string{
		"ascii": strings.Repeat("a", 200),
		"emoji": strings.Repeat("🎵", 200), // must never be split
		"cjk":   strings.Repeat("曲", 130),
	} {
		out := FitField(in, 128)
		if utf8.RuneCountInString(out) != 128 || !strings.HasSuffix(out, "…") || !utf8.ValidString(out) {
			t.Errorf("%s: %d runes, valid=%v", name, utf8.RuneCountInString(out), utf8.ValidString(out))
		}
	}
}

func TestPadField(t *testing.T) {
	if PadField("ab") != "ab" || PadField("4") != "4 " || utf8.RuneCountInString(PadField("")) != 2 {
		t.Errorf("got %q, %q, %q", PadField("ab"), PadField("4"), PadField(""))
	}
	if PadField("曲") != "曲 " {
		t.Errorf("one wide character must still be padded, got %q", PadField("曲"))
	}
}

func TestBuildActivityMapsTheFields(t *testing.T) {
	a := BuildActivity(track(), "https://art/512x512bb.jpg", nowMs)
	want := Activity{
		Type: 2, Details: "Oceans & Engines", State: "NIKI",
		LargeImageKey: "https://art/512x512bb.jpg", LargeImageText: "Nicole",
		StartTimestamp: nowMs - 100_000, EndTimestamp: nowMs - 100_000 + 336_000,
	}
	if a != want {
		t.Fatalf("got %+v, want %+v", a, want)
	}
}

func TestBuildActivityOmissions(t *testing.T) {
	if a := BuildActivity(track(), "", nowMs); a.LargeImageKey != "" || a.SmallImageText != "" {
		t.Errorf("unresolved artwork / playing: %+v", a)
	}
	noAlbum := track()
	noAlbum.Album = ""
	if a := BuildActivity(noAlbum, "", nowMs); a.LargeImageText != "" {
		t.Errorf("no album: %+v", a)
	}
	stream := track()
	stream.DurationSec, stream.PositionSec = 0, 0
	if a := BuildActivity(stream, "", nowMs); a.StartTimestamp != 0 || a.EndTimestamp != 0 {
		t.Errorf("unknown duration: %+v", a)
	}
	paused := track()
	paused.State = music.Paused
	if a := BuildActivity(paused, "", nowMs); a.SmallImageText != "Paused" || a.StartTimestamp != 0 || a.EndTimestamp != 0 {
		t.Errorf("paused: %+v", a)
	}
}

func TestBuildActivityPlaceholderAndTruncation(t *testing.T) {
	np := track()
	np.Artist = ""
	np.Title = strings.Repeat("a", 300)
	np.Album = strings.Repeat("b", 300)
	a := BuildActivity(np, "", nowMs)
	if a.State != "Unknown Artist" {
		t.Errorf("state = %q", a.State)
	}
	if utf8.RuneCountInString(a.Details) != 128 || utf8.RuneCountInString(a.LargeImageText) != 128 {
		t.Errorf("details %d runes, album %d runes", utf8.RuneCountInString(a.Details), utf8.RuneCountInString(a.LargeImageText))
	}
}
