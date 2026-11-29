#!/usr/bin/env bash
# Installiert bzw. aktualisiert remoteMe auf einem HackberryPi / Raspberry Pi (64 Bit, Wayland/labwc
# oder X11) per SSH, mit zwei Desktop-Symbolen. Keine Administratorrechte nötig.
#   deploy/install-hackberry.sh [ssh-host]      (Standard: hackberry aus ~/.ssh/config)
#   RM_SERVER=https://dein.server deploy/install-hackberry.sh
set -euo pipefail

HOST="${1:-hackberry}"
SERVER="${RM_SERVER:-https://remote.depes.ch}"
cd "$(dirname "$0")/.."
VERSION="$(grep -m1 '^var version' cmd/agent/agent.go | cut -d'"' -f2)"
TMP="$(mktemp -d)"; trap 'rm -rf "$TMP"' EXIT

echo "== Bauen ($VERSION, linux/arm64)"
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w -X main.defaultServer=$SERVER" -o "$TMP/remoteme" ./cmd/agent
swift packaging/macos/make-icon.swift "$TMP/icon-big.png"
sips -z 256 256 "$TMP/icon-big.png" --out "$TMP/icon.png" >/dev/null

echo "== Übertragen nach $HOST"
ssh -o BatchMode=yes "$HOST" 'mkdir -p ~/.local/share/remoteme ~/.local/share/applications ~/Desktop'
scp -q "$TMP/remoteme" "$HOST:.local/share/remoteme/remoteme.new"
scp -q "$TMP/icon.png" "$HOST:.local/share/remoteme/icon.png"

ssh -o BatchMode=yes "$HOST" "SERVER='$SERVER' bash -s" <<'REMOTE'
set -euo pipefail
D="$HOME/.local/share/remoteme"
# Läuft der Agent, nach dem Tausch neu starten (im Hintergrund, in der Desktop-Sitzung).
RUNNING=0
pgrep -x remoteme >/dev/null && RUNNING=1
pkill -x remoteme || true
mv -f "$D/remoteme.new" "$D/remoteme" && chmod 755 "$D/remoteme"

entry() { # Datei Name Kommentar Exec
  printf '%s\n' "[Desktop Entry]" "Type=Application" "Name=$2" "Comment=$3" "Exec=$4" \
    "Icon=$D/icon.png" "Terminal=false" "Categories=Utility;Network;" > "$HOME/.local/share/applications/$1"
  cp "$HOME/.local/share/applications/$1" "$HOME/Desktop/$1"
  chmod 755 "$HOME/Desktop/$1"
}
entry remoteme.desktop "remoteMe" "Diesen Computer zur Fernwartung freigeben" "$D/remoteme"
BROWSER="$(command -v chromium || command -v chromium-browser || true)"
if [ -n "$BROWSER" ]; then
  entry remoteme-control.desktop "remoteMe Steuern" "Andere Computer fernsteuern" "$BROWSER --app=$SERVER/ --user-data-dir=$HOME/.config/remoteMe/browser-control --password-store=basic --no-first-run --no-default-browser-check --disable-features=Translate"
fi
update-desktop-database "$HOME/.local/share/applications" 2>/dev/null || true

if [ "$RUNNING" = 1 ]; then
  RT="/run/user/$(id -u)"
  XDG_RUNTIME_DIR="$RT" WAYLAND_DISPLAY="$(cd "$RT" && ls -d wayland-? 2>/dev/null | head -1)" DISPLAY=:0 \
    setsid nohup "$D/remoteme" -background >/dev/null 2>&1 < /dev/null &
fi
echo "installiert: $("$D/remoteme" -version)"
REMOTE
