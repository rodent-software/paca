#!/bin/sh
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
out="$root/internal/agentbin/bin"
mkdir -p "$out"

build_agent() {
  os=$1
  arch=$2
  name=$3
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
    go build -trimpath -ldflags '-s -w' -o "$out/$name" ./cmd/paca-agent
}

cd "$root"
build_agent darwin arm64 paca-agent-darwin-arm64
build_agent windows amd64 paca-agent-windows-amd64.exe

go test -tags paca_embedded_agents ./internal/agentbin
go build -tags paca_embedded_agents -o "${PACA_GO_OUT:-$root/.build/paca-go}" ./cmd/paca
echo "built $out/paca-agent-darwin-arm64 and $out/paca-agent-windows-amd64.exe"
echo "host binary: ${PACA_GO_OUT:-$root/.build/paca-go}"
