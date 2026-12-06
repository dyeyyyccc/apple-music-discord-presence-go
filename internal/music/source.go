package music

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/logx"
)

// ScriptTimeout bounds one osascript run.
const ScriptTimeout = 4 * time.Second

// ErrNotAuthorized means macOS refused to let this process control Music.app.
// Retrying cannot fix it, so callers treat it as fatal.
var ErrNotAuthorized = errors.New("Not authorized to control Music.app. " +
	"Grant permission in System Settings → Privacy & Security → Automation, " +
	"enable Music for your terminal (or the launchd agent), then restart it.")

// Runner executes an AppleScript and returns its standard output.
type Runner func(ctx context.Context, script string, timeout time.Duration) (string, error)

// OsascriptRunner runs the script with /usr/bin/osascript.
func OsascriptRunner(ctx context.Context, script string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "osascript", "-e", script)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("osascript timed out after %s", timeout)
		}
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// AppleScriptSource polls Music.app through AppleScript.
type AppleScriptSource struct {
	run Runner
	log *logx.Logger
}

// NewAppleScriptSource uses run, or osascript when run is nil.
func NewAppleScriptSource(run Runner) *AppleScriptSource {
	if run == nil {
		run = OsascriptRunner
	}
	return &AppleScriptSource{run: run, log: logx.New("music")}
}

// Read returns the current track, or nil when nothing is playing. The only
// error it returns is ErrNotAuthorized; any other failure is logged and
// reported as "nothing known this tick" (nil, nil) so one bad poll does not
// take the daemon down.
func (s *AppleScriptSource) Read(ctx context.Context) (*NowPlaying, error) {
	out, err := s.run(ctx, NowPlayingScript, ScriptTimeout)
	if err != nil {
		// -1743 is errAEEventNotPermitted.
		if strings.Contains(err.Error(), "-1743") {
			return nil, ErrNotAuthorized
		}
		s.log.Warn("osascript failed: %v", err)
		return nil, nil
	}
	return ParseNowPlaying(out), nil
}
