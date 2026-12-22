#!/bin/sh
# Build the binaries a release attaches, with the guest agents embedded.
#
#   scripts/build-release.sh 0.2.0
#   VERSION=0.2.0 OUT=dist scripts/build-release.sh
#
# The host binary embeds the guest agents (Darwin, Windows amd64, and both
# Linux architectures) and Linux init, so they are built first into
# internal/agentbin/bin, where //go:embed finds them. Every binary is built with
# -trimpath and an empty build id, and the host carries the release version, so
# the same tag rebuilds byte for byte.
#
# Linux and Windows cross-compile with cgo off. The macOS host cannot: its
# Virtualization.framework bridge is cgo, and the Go toolchain needs the macOS
# SDK. This script therefore builds the Darwin binaries only when it runs on
# Darwin, which is what the release workflow's macOS job is for. It builds both
# arm64 and amd64 and ad-hoc signs each with the entitlements
# Virtualization.framework requires.
#
# On Linux it also builds the Windows host binary and packages it with the
# Windows guest agent and PowerShell scripts as paca-windows-amd64.zip. The
# macOS job skips that package so the two release jobs do not publish the same
# asset.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"

version=${1:-${VERSION:-}}
if [ -z "$version" ]; then
	version=$(git describe --tags --exact-match 2>/dev/null || true)
	version=${version#v}
fi
if [ -z "$version" ]; then
	echo "build-release: no version; pass one or check out a tag" >&2
	exit 2
fi
out=${2:-${OUT:-dist}}
# A local run reuses the working tree, so an old package or binary in the same
# directory would otherwise land in SHA256SUMS. KEEP_DIST=1 opts out.
if [ "${KEEP_DIST:-0}" != 1 ]; then
	rm -rf "$out"
fi
mkdir -p "$out" internal/agentbin/bin

agent_ldflags="-s -w -buildid= -X rodent.software/paca/internal/agentcmd.version=$version"

build_agent() { # os arch name
	CGO_ENABLED=0 GOOS=$1 GOARCH=$2 \
		go build -trimpath -ldflags "$agent_ldflags" \
		-o "internal/agentbin/bin/$3" ./cmd/paca-agent
}

echo "building guest agents"
build_agent darwin arm64 paca-agent-darwin-arm64
build_agent windows amd64 paca-agent-windows-amd64.exe
build_agent linux amd64 paca-agent-linux-amd64
build_agent linux arm64 paca-agent-linux-arm64
echo "building Linux guest init"
for arch in amd64 arm64; do
	CGO_ENABLED=0 GOOS=linux GOARCH="$arch" \
		go build -trimpath -ldflags '-s -w -buildid=' \
		-o "internal/agentbin/bin/paca-init-linux-$arch" ./cmd/paca-init
	CGO_ENABLED=0 GOOS=linux GOARCH="$arch" \
		go build -trimpath -ldflags '-s -w -buildid=' \
		-o "internal/agentbin/bin/paca-net-linux-$arch" ./cmd/paca-net
done

host_ldflags="-s -w -buildid= -X main.version=$version"
case "$(uname -s)" in
Linux)
	for arch in amd64 arm64; do
		echo "building paca-linux-$arch"
		CGO_ENABLED=0 GOOS=linux GOARCH="$arch" \
			go build -trimpath -tags paca_embedded_agents -ldflags "$host_ldflags" \
			-o "$out/paca-linux-$arch" ./cmd/paca
	done
	windows_tmp=$(mktemp -d)
	trap 'rm -rf "$windows_tmp"' 0
	echo "building paca-windows-amd64.zip"
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 \
		go build -trimpath -tags paca_embedded_agents -ldflags "$host_ldflags" \
		-o "$windows_tmp/paca.exe" ./cmd/paca
	go run ./scripts/windows-package \
		-version "$version" \
		-paca "$windows_tmp/paca.exe" \
		-agent internal/agentbin/bin/paca-agent-windows-amd64.exe \
		-packaging packaging \
		-out "$out/paca-windows-amd64.zip"
	;;
Darwin)
	for arch in arm64 amd64; do
		echo "building paca-darwin-$arch"
		CGO_ENABLED=1 GOOS=darwin GOARCH="$arch" \
			go build -trimpath -tags paca_embedded_agents -ldflags "$host_ldflags" \
			-o "$out/paca-darwin-$arch" ./cmd/paca
		# Virtualization.framework refuses a host without the entitlements below.
		codesign --force --sign - --entitlements packaging/macos.entitlements \
			"$out/paca-darwin-$arch" >/dev/null
		codesign --verify --strict "$out/paca-darwin-$arch"
	done
	;;
*)
	echo "build-release: unsupported host $(uname -s); run on Linux or macOS" >&2
	exit 2
	;;
esac

ls -l "$out"
