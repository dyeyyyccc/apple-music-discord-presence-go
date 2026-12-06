#!/bin/sh
# Install apple-music-discord-presence and start it at login.
#
#   curl -fsSL https://raw.githubusercontent.com/dyeyyyccc/apple-music-discord-presence-go/main/scripts/install.sh | sh
#
# To remove it again, run the same command ending in:  | sh -s uninstall
# To use your own Discord application, set DISCORD_CLIENT_ID before running.
set -eu

REPO="dyeyyyccc/apple-music-discord-presence-go"
NAME="apple-music-discord-presence"
LABEL="com.github.apple-music-discord-presence"
BIN_DIR="$HOME/.local/bin"
PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"
LOG="$HOME/Library/Logs/$NAME.log"
DOMAIN="gui/$(id -u)"

if [ "$(uname -s)" != "Darwin" ]; then
  echo "This only works on macOS: it reads the Music app." >&2
  exit 1
fi

if [ "${1:-}" = "uninstall" ]; then
  launchctl bootout "$DOMAIN/$LABEL" 2>/dev/null || true
  rm -f "$PLIST" "$BIN_DIR/$NAME"
  echo "Removed $NAME."
  exit 0
fi

case "$(uname -m)" in
  arm64) ARCH="arm64" ;;
  x86_64) ARCH="amd64" ;;
  *) echo "Unsupported Mac type: $(uname -m)" >&2; exit 1 ;;
esac

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
echo "Downloading $NAME ($ARCH)..."
curl -fsSL "https://github.com/$REPO/releases/latest/download/${NAME}_darwin_${ARCH}.tar.gz" -o "$TMP/release.tar.gz"
tar -xzf "$TMP/release.tar.gz" -C "$TMP"

mkdir -p "$BIN_DIR" "$(dirname "$PLIST")" "$(dirname "$LOG")"
install -m 755 "$TMP/$NAME" "$BIN_DIR/$NAME"

CLIENT_ID_XML=""
if [ -n "${DISCORD_CLIENT_ID:-}" ]; then
  CLIENT_ID_XML="  <key>EnvironmentVariables</key>
  <dict>
    <key>DISCORD_CLIENT_ID</key>
    <string>$DISCORD_CLIENT_ID</string>
  </dict>"
fi

cat > "$PLIST" <<PLIST_EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>$LABEL</string>
  <key>ProgramArguments</key>
  <array>
    <string>$BIN_DIR/$NAME</string>
  </array>
$CLIENT_ID_XML
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <dict>
    <key>SuccessfulExit</key>
    <false/>
  </dict>
  <key>ThrottleInterval</key>
  <integer>30</integer>
  <key>StandardOutPath</key>
  <string>$LOG</string>
  <key>StandardErrorPath</key>
  <string>$LOG</string>
  <key>ProcessType</key>
  <string>Background</string>
</dict>
</plist>
PLIST_EOF

# Stop a copy that is already running. bootout returns before the old one
# has fully gone, and starting the new one too early fails with
# "Bootstrap failed: 5", so wait for it.
if launchctl print "$DOMAIN/$LABEL" >/dev/null 2>&1; then
  launchctl bootout "$DOMAIN/$LABEL" 2>/dev/null || true
  i=0
  while launchctl print "$DOMAIN/$LABEL" >/dev/null 2>&1 && [ "$i" -lt 50 ]; do
    sleep 0.2
    i=$((i + 1))
  done
fi
if ! launchctl bootstrap "$DOMAIN" "$PLIST" 2>/dev/null; then
  sleep 2
  launchctl bootstrap "$DOMAIN" "$PLIST"
fi

echo "Installed. It is running now and will start again at login."
echo "macOS will ask once to let it control Music: click Allow."
echo "Log: $LOG"
