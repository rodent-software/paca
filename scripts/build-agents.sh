#!/bin/sh
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
out="$root/internal/agentbin/bin"
mkdir -p "$out"
agent_ldflags='-s -w'
if [ -n "${PACA_VERSION:-}" ]; then
  agent_ldflags="$agent_ldflags -X rodent.software/paca/internal/agentcmd.version=$PACA_VERSION"
fi

build_agent() {
  os=$1
  arch=$2
  name=$3
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
    go build -trimpath -ldflags "$agent_ldflags" -o "$out/$name" ./cmd/paca-agent
}

cd "$root"
build_agent darwin arm64 paca-agent-darwin-arm64
build_agent windows amd64 paca-agent-windows-amd64.exe
build_agent linux amd64 paca-agent-linux-amd64
build_agent linux arm64 paca-agent-linux-arm64
for arch in amd64 arm64; do
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" \
    go build -trimpath -ldflags '-s -w' -o "$out/paca-init-linux-$arch" ./cmd/paca-init
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" \
    go build -trimpath -ldflags '-s -w' -o "$out/paca-net-linux-$arch" ./cmd/paca-net
done

go test -tags paca_embedded_agents ./internal/agentbin
host="${PACA_GO_OUT:-$root/.build/paca-go}"
host_ldflags="-s -w"
if [ -n "${PACA_VERSION:-}" ]; then
  host_ldflags="$host_ldflags -X main.version=$PACA_VERSION"
fi
go build -tags paca_embedded_agents -ldflags "$host_ldflags" -o "$host" ./cmd/paca
if [ "$(uname -s)" = Darwin ]; then
  # Virtualization.framework refuses an unsigned host.
  codesign --force --sign - --entitlements "$root/packaging/macos.entitlements" "$host" >/dev/null
fi
echo "built the darwin, windows, and linux guest agents in $out"
echo "host binary: $host"
