// Command apple-music-discord-presence mirrors Apple Music's now-playing
// track into Discord Rich Presence.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/dyeyyyccc/apple-music-discord-presence-go/internal/app"
)

func main() {
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	os.Exit(app.Main(context.Background(), os.Args[1:], app.Deps{Signals: signals}))
}
