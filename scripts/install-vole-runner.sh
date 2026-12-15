#!/bin/sh
# Install a per-user launchd runner that leases Vole macOS jobs and runs them
# with Paca. The runner is scoped to the repositories and labels given here.
#
#   scripts/install-vole-runner.sh
#
# Override with environment variables, for example:
#   VOLE_REPOS="paca demo" VOLE_LABELS="macos arm64" VOLE_JOBS=2 \
#     scripts/install-vole-runner.sh
#
# It uses the SSH key of the invoking user, so that account needs the runner
# role on each repository (admins and maintainers are implicit). It does not
# install secrets, images, or Xcode.
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
VOLE_BIN=${VOLE_BIN:-$(command -v vole 2>/dev/null || true)}
if [ -z "${PACA_BIN:-}" ]; then
  PACA_BIN=$(command -v paca 2>/dev/null || true)
  if [ -z "$PACA_BIN" ] && [ -x "$ROOT/.build/paca-go" ]; then
    PACA_BIN=$ROOT/.build/paca-go
  fi
fi
PACA_HOME=${PACA_HOME:-$HOME/.paca}
VOLE_REMOTE=${VOLE_REMOTE:-ssh://git@rodent.software}
VOLE_REPOS=${VOLE_REPOS:-paca}
host_arch=$(uname -m)
case "$host_arch" in
x86_64 | amd64) host_arch=amd64 ;;
arm64 | aarch64) host_arch=arm64 ;;
esac
VOLE_LABELS=${VOLE_LABELS:-macos $host_arch}
VOLE_JOBS=${VOLE_JOBS:-2}
RUNNER_DIR=${RUNNER_DIR:-$HOME/Library/Caches/vole-runner}
LOG_DIR=${LOG_DIR:-$HOME/Library/Logs/vole-runner}
KNOWN_HOSTS=${KNOWN_HOSTS:-$HOME/.ssh/known_hosts}
LABEL=${LABEL:-software.rodent.vole-runner}

die() { echo "install-vole-runner: $*" >&2; exit 1; }

[ -n "$VOLE_BIN" ] && [ -x "$VOLE_BIN" ] || die "vole is not on PATH; set VOLE_BIN"
[ -x "$PACA_BIN" ] || die "paca is not installed; install it or run scripts/build-agents.sh"
[ "$VOLE_JOBS" -ge 1 ] 2>/dev/null || die "VOLE_JOBS must be at least 1"
[ -r "$KNOWN_HOSTS" ] || die "missing $KNOWN_HOSTS; populate it with ssh-keyscan"
[ -f "$PACA_HOME/vms/tahoe-base/agent.json" ] || \
  echo "install-vole-runner: warning: no prepared tahoe-base image under $PACA_HOME" >&2

# --executor is the contract this service needs; refuse an older CLI rather
# than installing a runner that silently falls back to containers.
"$VOLE_BIN" help runner 2>&1 | grep -q -- '--executor' || \
  die "the vole CLI is too old for --executor; install the Vole build with the Paca backend"

mkdir -p "$HOME/Library/LaunchAgents" "$RUNNER_DIR" "$LOG_DIR"
PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"

ARGS=""
for repo in $VOLE_REPOS; do
  ARGS="$ARGS
    <string>--repos</string><string>$repo</string>"
done
for label in $VOLE_LABELS; do
  ARGS="$ARGS
    <string>--label</string><string>$label</string>"
done

cat > "$PLIST" <<PLIST_EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$LABEL</string>
  <key>ProgramArguments</key>
  <array>
    <string>$VOLE_BIN</string>
    <string>runner</string>
    <string>--remote</string><string>$VOLE_REMOTE</string>
    <string>--dir</string><string>$RUNNER_DIR</string>
    <string>--executor</string><string>paca</string>
    <string>--jobs</string><string>$VOLE_JOBS</string>
    <string>--known-hosts</string><string>$KNOWN_HOSTS</string>$ARGS
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>HOME</key><string>$HOME</string>
    <key>PATH</key><string>$HOME/go/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
    <key>PACA_BIN</key><string>$PACA_BIN</string>
    <key>PACA_HOME</key><string>$PACA_HOME</string>
  </dict>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ThrottleInterval</key><integer>10</integer>
  <key>ProcessType</key><string>Background</string>
  <key>StandardOutPath</key><string>$LOG_DIR/runner.log</string>
  <key>StandardErrorPath</key><string>$LOG_DIR/runner.err</string>
</dict>
</plist>
PLIST_EOF

plutil -lint "$PLIST" >/dev/null
launchctl bootout "gui/$(id -u)" "$PLIST" 2>/dev/null || true
launchctl bootstrap "gui/$(id -u)" "$PLIST"
launchctl kickstart -k "gui/$(id -u)/$LABEL"
echo "installed $LABEL"
echo "  repos: $VOLE_REPOS"
echo "  labels: $VOLE_LABELS"
echo "  jobs: $VOLE_JOBS (macOS VM budget: 2)"
echo "  logs: $LOG_DIR/runner.err"
