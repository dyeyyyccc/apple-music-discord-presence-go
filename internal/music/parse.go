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
	if len(f) != 7 {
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
	return &NowPlaying{
		PersistentID: text(f[1]),
		Title:        text(f[2]),
		Artist:       text(f[3]),
		Album:        text(f[4]),
		DurationSec:  dur,
		PositionSec:  pos,
		State:        state,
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
