package music

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/logx"
)

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := logx.SetOutput(&buf)
	t.Cleanup(func() { logx.SetOutput(prev) })
	return &buf
}

func fixed(out string, err error) Runner {
	return func(context.Context, string, time.Duration) (string, error) { return out, err }
}

func TestSourceReturnsTheParsedTrack(t *testing.T) {
	src := NewAppleScriptSource(fixed(row("playing", "ID", "T", "A", "Al", "10", "1")+"\n", nil))
	np, err := src.Read(context.Background())
	if err != nil || np == nil || np.Title != "T" || np.State != Playing {
		t.Fatalf("got %+v, %v", np, err)
	}
}

func TestSourcePassesScriptAndTimeout(t *testing.T) {
	var gotScript string
	var gotTimeout time.Duration
	src := NewAppleScriptSource(func(_ context.Context, script string, timeout time.Duration) (string, error) {
		gotScript, gotTimeout = script, timeout
		return Stopped, nil
	})
	if _, err := src.Read(context.Background()); err != nil {
		t.Fatal(err)
	}
	if gotScript != NowPlayingScript || gotTimeout != 4*time.Second {
		t.Fatalf("script matches: %v, timeout: %v", gotScript == NowPlayingScript, gotTimeout)
	}
}

func TestSourceReturnsNilWhenMusicIsNotRunning(t *testing.T) {
	np, err := NewAppleScriptSource(fixed(NotRunning, nil)).Read(context.Background())
	if np != nil || err != nil {
		t.Fatalf("got %+v, %v", np, err)
	}
}

func TestSourceLogsAndReturnsAnErrorWhenTheRunnerFails(t *testing.T) {
	logs := captureLogs(t)
	np, err := NewAppleScriptSource(fixed("", errors.New("osascript timed out after 4s"))).Read(context.Background())
	if np != nil || err == nil || !strings.Contains(err.Error(), "osascript timed out") {
		t.Fatalf("got %+v, %v", np, err)
	}
	if !strings.Contains(logs.String(), "osascript failed: osascript timed out") {
		t.Fatalf("log was %q", logs.String())
	}
}

func TestSourceKeepsAFailedReadDistinctFromIdle(t *testing.T) {
	cases := map[string]string{
		"unavailable": Unavailable,
		"garbage":     "not a track",
		"short row":   row("playing", "ID", "T"),
	}
	for name, out := range cases {
		np, err := NewAppleScriptSource(fixed(out, nil)).Read(context.Background())
		if np != nil || err == nil {
			t.Errorf("%s: got %+v, %v; a failed read must not look like idle", name, np, err)
		}
	}
	np, err := NewAppleScriptSource(fixed("  ", nil)).Read(context.Background())
	if np != nil || err != nil {
		t.Errorf("blank output is idle, got %+v, %v", np, err)
	}
}

func TestSourceReportsDeniedAutomationPermission(t *testing.T) {
	denied := errors.New("exit status 1: execution error: Not authorized to send Apple events to Music. (-1743)")
	_, err := NewAppleScriptSource(fixed("", denied)).Read(context.Background())
	if !errors.Is(err, ErrNotAuthorized) {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(err.Error(), "Privacy & Security → Automation") {
		t.Fatalf("message lacks remediation: %q", err)
	}
}
