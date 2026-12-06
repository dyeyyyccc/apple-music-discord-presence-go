package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/discord"
	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/logx"
	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/music"
)

func TestMain(m *testing.M) {
	logx.SetOutput(io.Discard)
	os.Exit(m.Run())
}

func env(kv ...string) func(string) string {
	m := map[string]string{}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return func(k string) string { return m[k] }
}

func TestParseOptions(t *testing.T) {
	opts, err := ParseOptions([]string{"--client-id", "flag"}, env("DISCORD_CLIENT_ID", "env"))
	if err != nil || opts.ClientID != "flag" || opts.PollInterval != 2*time.Second || opts.Once {
		t.Fatalf("flag wins, defaults apply: %+v, %v", opts, err)
	}
	opts, err = ParseOptions([]string{"--poll-interval", "750", "--once"}, env("DISCORD_CLIENT_ID", "env"))
	if err != nil || opts.ClientID != "env" || opts.PollInterval != 750*time.Millisecond || !opts.Once {
		t.Fatalf("env fallback, custom values: %+v, %v", opts, err)
	}
	opts, err = ParseOptions(nil, env())
	if err != nil || opts.ClientID != DefaultClientID {
		t.Fatalf("built-in client id: %+v, %v", opts, err)
	}
	if opts, err := ParseOptions([]string{"--version"}, env()); err != nil || !opts.Version {
		t.Fatalf("--version: %+v, %v", opts, err)
	}
	for _, args := range [][]string{{"--help"}, {"--help", "--client-id", "x"}, {"-h"}} {
		if opts, err := ParseOptions(args, env()); err != nil || !opts.Help {
			t.Errorf("%v: %+v, %v", args, opts, err)
		}
	}
}

func TestParseOptionsUsageErrors(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"--client-id", "x", "--poll-interval", "fast"}, `must be an integer number of milliseconds, got "fast"`},
		{[]string{"--client-id", "x", "--poll-interval", "10"}, "must be at least 500ms"},
		{[]string{"--client-id", "x", "--nope"}, "nope"},
		{[]string{"--client-id", "x", "stray"}, `unexpected argument "stray"`},
	}
	for _, c := range cases {
		_, err := ParseOptions(c.args, env())
		var usage *UsageError
		if !errors.As(err, &usage) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: got %v, want a UsageError containing %q", c.args, err, c.want)
		}
	}
}

type fakeSource struct {
	np  *music.NowPlaying
	err error
}

func (s fakeSource) Read(context.Context) (*music.NowPlaying, error) { return s.np, s.err }

type fakePresence struct {
	mu     sync.Mutex
	lands  bool
	sets   []discord.Activity
	clears int
	closed bool
}

func (p *fakePresence) Set(a discord.Activity) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sets = append(p.sets, a)
	return p.lands
}
func (p *fakePresence) Clear() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.clears++
	return true
}
func (p *fakePresence) Close()             { p.mu.Lock(); p.closed = true; p.mu.Unlock() }
func (p *fakePresence) ReconnectIfNeeded() {}

func (p *fakePresence) snapshot() (sets, clears int, closed bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.sets), p.clears, p.closed
}

type noArt struct{}

func (noArt) Resolve(context.Context, string, string, string) string { return "" }

var playing = &music.NowPlaying{PersistentID: "1", Title: "Song", Artist: "Artist", Album: "Album",
	DurationSec: 100, State: music.Playing}

func run(t *testing.T, args []string, src fakeSource, p *fakePresence, signals <-chan os.Signal) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = Main(context.Background(), args, Deps{
		Getenv: env(), Stdout: &out, Stderr: &errOut, Signals: signals,
		Source: src, Artwork: noArt{},
		NewPresence: func(string) Presence { return p },
	})
	return code, out.String(), errOut.String()
}

func TestMainHelpAndUsage(t *testing.T) {
	code, stdout, stderr := run(t, []string{"--help"}, fakeSource{}, &fakePresence{}, nil)
	if code != 0 || stdout != Usage || stderr != "" {
		t.Errorf("--help: code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, stdout, stderr = run(t, []string{"--nope"}, fakeSource{}, &fakePresence{}, nil)
	if code != 2 || stdout != "" || !strings.Contains(stderr, "nope") || !strings.HasSuffix(stderr, Usage) {
		t.Errorf("unknown flag: code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, stdout, _ = run(t, []string{"--version"}, fakeSource{}, &fakePresence{}, nil)
	if code != 0 || stdout != "apple-music-discord-presence dev\n" {
		t.Errorf("--version: code %d, stdout %q", code, stdout)
	}
}

func TestMainOnce(t *testing.T) {
	once := []string{"--client-id", "x", "--once"}

	p := &fakePresence{lands: true}
	if code, _, _ := run(t, once, fakeSource{np: playing}, p, nil); code != 0 {
		t.Errorf("publish landed: exit %d", code)
	}
	if sets, _, closed := p.snapshot(); sets != 1 || !closed {
		t.Errorf("sets=%d closed=%v", sets, closed)
	}

	p = &fakePresence{lands: false}
	if code, _, _ := run(t, once, fakeSource{np: playing}, p, nil); code != 1 {
		t.Errorf("publish did not land: exit %d, want 1", code)
	}

	p = &fakePresence{}
	if code, _, _ := run(t, once, fakeSource{}, p, nil); code != 0 {
		t.Errorf("nothing to publish: exit %d", code)
	}
	if sets, clears, _ := p.snapshot(); sets != 0 || clears != 0 {
		t.Errorf("idle run touched Discord: sets=%d clears=%d", sets, clears)
	}

	if code, _, _ := run(t, once, fakeSource{err: music.ErrNotAuthorized}, &fakePresence{}, nil); code != 1 {
		t.Errorf("not authorized: exit %d, want 1", code)
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestMainDaemonClearsThePresenceOnSignal(t *testing.T) {
	p := &fakePresence{lands: true}
	signals := make(chan os.Signal, 2)
	exit := make(chan int, 1)
	go func() {
		code, _, _ := run(t, []string{"--client-id", "x", "--poll-interval", "500"}, fakeSource{np: playing}, p, signals)
		exit <- code
	}()
	waitFor(t, "the first publish", func() bool { sets, _, _ := p.snapshot(); return sets == 1 })
	signals <- syscall.SIGTERM
	select {
	case code := <-exit:
		if code != 0 {
			t.Fatalf("exit %d", code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("daemon did not exit after SIGTERM")
	}
	if _, clears, closed := p.snapshot(); clears != 1 || !closed {
		t.Fatalf("clears=%d closed=%v", clears, closed)
	}
}

func TestMainDaemonExitsWhenAuthorizationIsLost(t *testing.T) {
	p := &fakePresence{lands: true}
	code, _, _ := run(t, []string{"--client-id", "x"}, fakeSource{err: music.ErrNotAuthorized}, p, nil)
	if _, clears, closed := p.snapshot(); code != 1 || clears != 1 || !closed {
		t.Fatalf("code=%d clears=%d closed=%v", code, clears, closed)
	}
}

func TestWithin(t *testing.T) {
	if !within(time.Second, func() {}) {
		t.Error("fast work should finish in time")
	}
	if within(10*time.Millisecond, func() { select {} }) {
		t.Error("work that never settles must be abandoned")
	}
}
