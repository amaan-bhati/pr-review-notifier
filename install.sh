#!/usr/bin/env bash
# install.sh: build prwatch and optionally run it in the background on login.
#
#   ./install.sh                 build and install to ~/.local/bin
#   ./install.sh --service       also start it on login (launchd on macOS, systemd on Linux)
#   ./install.sh --uninstall     remove the binary and the background service
#
# Extra flags after "--" are passed to prwatch in the service, e.g.
#   ./install.sh --service -- --interval 2m --webhook https://hooks.slack.com/...
set -euo pipefail

BIN_DIR="${PRWATCH_BIN_DIR:-$HOME/.local/bin}"
LABEL="dev.prwatch"
SERVICE=0
UNINSTALL=0
EXTRA=()

while [[ $# -gt 0 ]]; do
  case "$1" in
    --service) SERVICE=1 ;;
    --uninstall) UNINSTALL=1 ;;
    --) shift; EXTRA=("$@"); break ;;
    -h|--help) sed -n '2,10p' "$0"; exit 0 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
  shift
done

say() { printf '\033[1m==>\033[0m %s\n' "$*"; }
os="$(uname -s)"
plist="$HOME/Library/LaunchAgents/$LABEL.plist"
unit="$HOME/.config/systemd/user/prwatch.service"

if [[ $UNINSTALL -eq 1 ]]; then
  if [[ "$os" == "Darwin" && -f "$plist" ]]; then
    launchctl bootout "gui/$(id -u)" "$plist" 2>/dev/null || true
    rm -f "$plist"
  elif [[ -f "$unit" ]]; then
    systemctl --user disable --now prwatch.service 2>/dev/null || true
    rm -f "$unit"
  fi
  rm -f "$BIN_DIR/prwatch"
  say "prwatch removed (state kept in your config dir under prwatch/)"
  exit 0
fi

command -v go >/dev/null || { echo "Go 1.24+ is required: https://go.dev/dl/" >&2; exit 1; }
cd "$(dirname "$0")"
mkdir -p "$BIN_DIR"
say "building prwatch"
go build -trimpath -ldflags "-s -w" -o "$BIN_DIR/prwatch" .
say "installed $BIN_DIR/prwatch"
case ":$PATH:" in *":$BIN_DIR:"*) ;; *) say "add $BIN_DIR to your PATH" ;; esac

if ! "$BIN_DIR/prwatch" --once --no-desktop >/dev/null 2>&1; then
  say "auth check failed: run 'gh auth login' or export GITHUB_TOKEN"
fi

[[ $SERVICE -eq 1 ]] || exit 0

path_env="$BIN_DIR:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin"
if [[ "$os" == "Darwin" ]]; then
  mkdir -p "$(dirname "$plist")" "$HOME/Library/Logs"
  args="<string>$BIN_DIR/prwatch</string>"
  for a in "${EXTRA[@]+"${EXTRA[@]}"}"; do args+="<string>$a</string>"; done
  cat > "$plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>$LABEL</string>
  <key>ProgramArguments</key><array>$args</array>
  <key>EnvironmentVariables</key><dict><key>PATH</key><string>$path_env</string></dict>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardOutPath</key><string>$HOME/Library/Logs/prwatch.log</string>
  <key>StandardErrorPath</key><string>$HOME/Library/Logs/prwatch.log</string>
</dict></plist>
EOF
  launchctl bootout "gui/$(id -u)" "$plist" 2>/dev/null || true
  launchctl bootstrap "gui/$(id -u)" "$plist"
  say "running in background (logs: ~/Library/Logs/prwatch.log)"
else
  mkdir -p "$(dirname "$unit")"
  cat > "$unit" <<EOF
[Unit]
Description=prwatch PR notifier
After=network-online.target

[Service]
Environment=PATH=$path_env
ExecStart=$BIN_DIR/prwatch ${EXTRA[*]+"${EXTRA[*]}"}
Restart=on-failure
RestartSec=30

[Install]
WantedBy=default.target
EOF
  systemctl --user daemon-reload
  systemctl --user enable --now prwatch.service
  say "running in background (logs: journalctl --user -u prwatch -f)"
fi
