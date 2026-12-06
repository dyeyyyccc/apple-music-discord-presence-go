// Package logx is a tiny levelled logger that writes one line per event.
package logx

import (
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

var (
	mu  sync.Mutex
	out io.Writer = os.Stderr
)

// SetOutput redirects every logger and returns the previous writer.
func SetOutput(w io.Writer) io.Writer {
	mu.Lock()
	defer mu.Unlock()
	prev := out
	out = w
	return prev
}

// Logger tags each line with a component name.
type Logger struct{ name string }

// New returns a logger for the named component.
func New(name string) *Logger { return &Logger{name: name} }

func (l *Logger) write(level, format string, args ...any) {
	line := fmt.Sprintf("%s %s [%s] %s\n",
		time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), level, l.name, fmt.Sprintf(format, args...))
	mu.Lock()
	defer mu.Unlock()
	_, _ = io.WriteString(out, line)
}

func (l *Logger) Info(format string, args ...any)  { l.write("INFO ", format, args...) }
func (l *Logger) Warn(format string, args ...any)  { l.write("WARN ", format, args...) }
func (l *Logger) Error(format string, args ...any) { l.write("ERROR", format, args...) }
