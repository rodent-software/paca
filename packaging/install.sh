#!/bin/sh
# Install Paca.
#
# The release publishes this file as install.sh and serves it at
# /<repository>/channels/<channel>/install.sh. On Linux it detects the
# distribution, installs the release key and a package source, and then hands the
# install to apt, dnf, or pacman, so package and repository signature checks stay
# with the package manager. On macOS there is no package manager to hand off to,
# so it installs the release binary itself after checking it against the
# release's SHA256SUMS.
#
# The key is pinned twice: its SHA-256 and its fingerprint. Both belong to
# packaging/keys/paca-release.asc, which sign-release.py publishes verbatim, so
# a host that serves a different key is refused before any file is written.
# Rotating the release key means updating the two constants below in the same
# change; scripts/check-install.sh fails when they disagree with the committed
# key.
#
# Run with --help for the options. This file is POSIX sh and is tested by
# scripts/check-install.sh in every push.
set -eu

PACA_KEY_SHA256=f7323271e91b68c39834b6b60a5ef453f0ff6832cd8d4f92175cace2e0690595
PACA_KEY_FPR=88564583FA9FBC7CACC6E43BC4F6301BC51CCBA8

BASE=https://rodent.software/paca
CHANNEL=stable
PIN=
REPO_ONLY=0
DRY_RUN=0
ROOT=/
KEY_FILE=

PROG=paca-install

usage() {
	cat <<'EOF'
Install Paca.

Usage: install.sh [options]

Options:
  --channel <name>  follow this release channel (default: stable)
  --version <tag>   install a pinned release, for example v0.2.0
  --repo-only       write the key and repository, do not install (Linux)
  --dry-run         print the plan, change nothing
  --yes             accepted for non-interactive callers
  --root <dir>      write configuration under <dir> (Linux), or install the
                    binary under <dir>/usr/local (macOS); does not use sudo
  --key <file>      use a local release key instead of downloading it (Linux)
  -h, --help        show this help

On Linux the script supports Debian and Ubuntu, Fedora, RHEL, Rocky, and
AlmaLinux, and Arch Linux, and hands the install to the package manager. On any
other distribution it stops and points at the manual steps. On macOS it installs
the release binary into /usr/local/bin when run as root, and into ~/.local/bin
otherwise, after checking it against the release's SHA256SUMS.
EOF
}

log() {
	printf '%s: %s\n' "$PROG" "$*"
}

die() {
	printf '%s: %s\n' "$PROG" "$*" >&2
	exit 1
}

fetch() {
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --retry 3 --retry-delay 2 -o "$2" "$1"
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$2" "$1"
	else
		die "curl or wget is required to download $1"
	fi
}

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | awk '{print $1}'
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | awk '{print $1}'
	elif command -v openssl >/dev/null 2>&1; then
		openssl dgst -sha256 -r "$1" | awk '{print $1}'
	else
		die "sha256sum, shasum, or openssl is required to verify the release key"
	fi
}

while [ "$#" -gt 0 ]; do
	case "$1" in
	--channel)
		[ "$#" -ge 2 ] || die "--channel needs a value"
		[ -n "$2" ] || die "--channel needs a value"
		CHANNEL=$2
		shift 2
		;;
	--channel=*)
		CHANNEL=${1#*=}
		[ -n "$CHANNEL" ] || die "--channel needs a value"
		shift
		;;
	--version)
		[ "$#" -ge 2 ] || die "--version needs a value"
		[ -n "$2" ] || die "--version needs a value"
		PIN=$2
		shift 2
		;;
	--version=*)
		PIN=${1#*=}
		[ -n "$PIN" ] || die "--version needs a value"
		shift
		;;
	--repo-only)
		REPO_ONLY=1
		shift
		;;
	--dry-run)
		DRY_RUN=1
		shift
		;;
	--yes | -y)
		shift
		;;
	--root)
		[ "$#" -ge 2 ] || die "--root needs a value"
		[ -n "$2" ] || die "--root needs a value"
		ROOT=$2
		shift 2
		;;
	--root=*)
		ROOT=${1#*=}
		[ -n "$ROOT" ] || die "--root needs a value"
		shift
		;;
	--key)
		[ "$#" -ge 2 ] || die "--key needs a value"
		[ -n "$2" ] || die "--key needs a value"
		KEY_FILE=$2
		shift 2
		;;
	--key=*)
		KEY_FILE=${1#*=}
		[ -n "$KEY_FILE" ] || die "--key needs a value"
		shift
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		die "unknown option: $1 (try --help)"
		;;
	esac
done

case "$CHANNEL" in
'' | *[!A-Za-z0-9._-]*)
	die "invalid channel name: $CHANNEL"
	;;
esac

if [ -n "$PIN" ]; then
	case "$PIN" in
	v*) ;;
	*) PIN="v$PIN" ;;
	esac
	case "$PIN" in
	*[!A-Za-z0-9._-]*)
		die "invalid release version: $PIN"
		;;
	esac
	BASE_URL="$BASE/releases/$PIN/artifacts"
else
	BASE_URL="$BASE/channels/$CHANNEL"
fi

case "$ROOT" in
/) ;;
/*) ROOT=${ROOT%/} ;;
*) die "--root must be an absolute path" ;;
esac
[ -n "$ROOT" ] || ROOT=/
if [ "$ROOT" = / ]; then
	ETC=/etc
else
	ETC="$ROOT/etc"
fi
OS_RELEASE="$ETC/os-release"

if [ -n "$KEY_FILE" ]; then
	KEY_SOURCE=$KEY_FILE
else
	KEY_SOURCE="$BASE_URL/paca-release-key.asc"
fi

detect() {
	case "$(uname -s)" in
	Darwin)
		FAMILY=darwin
		DISTRO=macOS
		ARCH=$(uname -m)
		# The release names its macOS binaries after Go's GOARCH, not after
		# uname's spelling of the same architecture.
		case "$ARCH" in
		arm64) ;;
		# Paca's macOS runtime is a cgo bridge to Virtualization.framework and
		# is built on Apple silicon. No Intel macOS binary is published.
		x86_64 | amd64) die "Paca's macOS runtime requires Apple silicon; this release has no Intel macOS binary" ;;
		*) die "unsupported architecture: $ARCH" ;;
		esac
		return
		;;
	Linux) ;;
	*)
		die "unsupported operating system '$(uname -s)'; this script installs Paca on Linux and macOS"
		;;
	esac
	if [ ! -r "$OS_RELEASE" ]; then
		die "cannot read $OS_RELEASE; this script needs a Linux distribution that provides it"
	fi
	# shellcheck disable=SC1090,SC1091
	. "$OS_RELEASE"
	DISTRO=${ID:-unknown}
	ids=" ${ID:-} ${ID_LIKE:-} "
	case "$ids" in
	*" debian "* | *" ubuntu "*)
		FAMILY=apt
		;;
	*" fedora "* | *" rhel "* | *" centos "* | *" rocky "* | *" almalinux "*)
		FAMILY=dnf
		;;
	*" arch "*)
		FAMILY=pacman
		;;
	*)
		die "unsupported distribution '$DISTRO' (ID_LIKE='${ID_LIKE:-}'); add the repository by hand: https://paca.rodent.software/install/#add-the-repository-by-hand"
		;;
	esac
	ARCH=$(uname -m)
	case "$ARCH" in
	x86_64 | amd64 | aarch64 | arm64) ;;
	*) die "unsupported architecture: $ARCH" ;;
	esac
}

hint() {
	case "$FAMILY" in
	apt) echo "apt-get update && apt-get install paca" ;;
	dnf) echo "dnf install paca" ;;
	pacman) echo "pacman -Syu paca" ;;
	esac
}

# macOS has no package manager to hand the work to, so the script installs the
# binary itself. Running as root installs for the machine; otherwise it installs
# for the account. --root puts it under a directory instead, which is what an
# image build or a test wants.
prepare_macos() {
	[ "$FAMILY" = darwin ] || return 0
	ASSET="paca-darwin-$ARCH"
	if [ "$ROOT" != / ]; then
		DEST="$ROOT/usr/local/bin"
	elif [ "$(id -u)" -eq 0 ]; then
		DEST=/usr/local/bin
	else
		[ -n "${HOME:-}" ] || die "HOME is not set; run as root to install into /usr/local/bin"
		DEST="$HOME/.local/bin"
	fi
}

# A Homebrew installation owns its own copy of the binary, and two copies shadow
# each other in PATH order, so this defers to it instead of writing a second one.
# A --root install is building an image or running a test, not this machine, so it
# is left alone.
homebrew_managed() {
	[ "$FAMILY" = darwin ] || return 1
	[ "$ROOT" = / ] || return 1
	command -v brew >/dev/null 2>&1 || return 1
	brew list --formula paca >/dev/null 2>&1
}

plan() {
	if [ -n "$PIN" ]; then
		log "would install release $PIN from $BASE_URL"
	else
		log "would follow channel $CHANNEL at $BASE_URL"
	fi
	log "detected $DISTRO ($FAMILY) on $ARCH"
	case "$FAMILY" in
	darwin)
		if [ "$REPO_ONLY" = 1 ]; then
			log "would refuse --repo-only: macOS installs the binary, not a repository"
			return 0
		fi
		if homebrew_managed; then
			log "would leave the Homebrew installation alone; upgrade with: brew upgrade paca"
			return 0
		fi
		log "would install $ASSET into $DEST"
		log "would check it against $BASE_URL/SHA256SUMS.darwin"
		return 0
		;;
	esac
	log "release key: $KEY_SOURCE (sha256 $PACA_KEY_SHA256, fingerprint $PACA_KEY_FPR)"
	case "$FAMILY" in
	apt)
		log "would write $ETC/apt/keyrings/paca.asc and $ETC/apt/sources.list.d/paca.list"
		;;
	dnf)
		log "would write $ETC/pki/rpm-gpg/RPM-GPG-KEY-paca and $ETC/yum.repos.d/paca.repo"
		;;
	pacman)
		log "would add [paca] to $ETC/pacman.conf and import the key into the pacman keyring"
		;;
	esac
	if [ "$REPO_ONLY" = 1 ] || [ "$ROOT" != / ]; then
		log "would stop after the repository; install with: $(hint)"
	else
		log "would run: $(hint)"
	fi
}

verify_key() {
	actual=$(sha256 "$1")
	if [ "$actual" != "$PACA_KEY_SHA256" ]; then
		die "release key checksum mismatch: expected $PACA_KEY_SHA256, got $actual"
	fi
	if command -v gpg >/dev/null 2>&1; then
		fingerprint=$(gpg --batch --with-colons --import-options show-only --import "$1" 2>/dev/null |
			awk -F: '$1 == "fpr" {print $10; exit}')
		if [ "$fingerprint" != "$PACA_KEY_FPR" ]; then
			die "release key fingerprint mismatch: expected $PACA_KEY_FPR, got ${fingerprint:-none}"
		fi
	fi
}

configure_apt() {
	install -d -m 0755 "$ETC/apt/keyrings" "$ETC/apt/sources.list.d"
	install -m 0644 "$tmp/key.asc" "$ETC/apt/keyrings/paca.asc"
	printf 'deb [signed-by=/etc/apt/keyrings/paca.asc] %s/apt ./\n' "$BASE_URL" >"$tmp/paca.list"
	install -m 0644 "$tmp/paca.list" "$ETC/apt/sources.list.d/paca.list"
}

configure_dnf() {
	install -d -m 0755 "$ETC/pki/rpm-gpg" "$ETC/yum.repos.d"
	install -m 0644 "$tmp/key.asc" "$ETC/pki/rpm-gpg/RPM-GPG-KEY-paca"
	{
		printf '[paca]\n'
		printf 'name=Paca\n'
		printf 'baseurl=%s/yum/\n' "$BASE_URL"
		printf 'enabled=1\n'
		printf 'gpgcheck=1\n'
		printf 'repo_gpgcheck=1\n'
		printf 'gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-paca\n'
	} >"$tmp/paca.repo"
	install -m 0644 "$tmp/paca.repo" "$ETC/yum.repos.d/paca.repo"
	if [ "$ROOT" = / ]; then
		rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-paca
	fi
}

configure_pacman() {
	install -d -m 0755 "$ETC"
	if [ ! -e "$ETC/pacman.conf" ]; then
		: >"$ETC/pacman.conf"
	fi
	if ! grep -q '^\[paca\]$' "$ETC/pacman.conf"; then
		{
			printf '\n[paca]\n'
			printf 'Server = %s/pacman/$arch\n' "$BASE_URL"
			printf 'SigLevel = Required DatabaseRequired\n'
		} >>"$ETC/pacman.conf"
	fi
	if [ "$ROOT" = / ]; then
		[ -d /etc/pacman.d/gnupg ] || pacman-key --init
		pacman-key --add "$tmp/key.asc"
		pacman-key --lsign-key "$PACA_KEY_FPR"
	fi
}

install_package() {
	case "$FAMILY" in
	apt)
		apt-get update
		DEBIAN_FRONTEND=noninteractive apt-get install -y paca
		;;
	dnf)
		dnf install -y paca
		;;
	pacman)
		pacman -Syu --needed --noconfirm paca
		;;
	esac
}

# macOS: no package manager is left to verify anything, so the binary is checked
# against the release's own SHA256SUMS instead. That list is fetched from the host
# that served the binary, so it authenticates the transfer but not the release;
# the detached signature over it is what docs/install.md#verify-a-direct-download documents, and checking that
# needs gpg, which a stock macOS does not ship.
install_binary() {
	if ! fetch "$BASE_URL/$ASSET" "$tmp/paca"; then
		die "cannot download $ASSET from $BASE_URL; this release may not publish macOS binaries"
	fi
	# The macOS binary is produced on a macOS runner, in a second job, so it has
	# its own checksum list. A single-list release is accepted too.
	sums=SHA256SUMS.darwin
	if ! fetch "$BASE_URL/$sums" "$tmp/$sums"; then
		sums=SHA256SUMS
		if ! fetch "$BASE_URL/$sums" "$tmp/$sums"; then
			die "cannot download a checksum list from $BASE_URL, so the download cannot be checked"
		fi
	fi
	want=$(awk -v asset="$ASSET" '$2 == asset { print $1; exit }' "$tmp/$sums")
	[ -n "$want" ] || die "$sums does not name $ASSET"
	actual=$(sha256 "$tmp/paca")
	[ "$actual" = "$want" ] || die "$ASSET checksum mismatch: expected $want, got $actual"
	install -d -m 0755 "$DEST"
	install -m 0755 "$tmp/paca" "$DEST/paca"
	log "installed $DEST/paca"
	case ":$PATH:" in
	*":$DEST:"*) ;;
	*) log "add $DEST to PATH to run paca" ;;
	esac
	log "checked against $BASE_URL/$sums; for a signature check see https://paca.rodent.software/packaging/#verify-a-direct-download"
}

detect
prepare_macos

if [ "$DRY_RUN" = 1 ]; then
	plan
	exit 0
fi

if [ "$FAMILY" = darwin ]; then
	if [ "$REPO_ONLY" = 1 ]; then
		die "--repo-only configures a package manager; macOS installs the binary"
	fi
	if homebrew_managed; then
		die "paca is installed by Homebrew; upgrade it with: brew upgrade paca"
	fi
elif [ "$ROOT" = / ] && [ "$(id -u)" -ne 0 ]; then
	die "run as root, for example: curl -fsSL $BASE_URL/install.sh | sudo sh"
fi
if [ -n "$KEY_FILE" ] && [ ! -r "$KEY_FILE" ]; then
	die "cannot read key file: $KEY_FILE"
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' 0

if [ "$FAMILY" = darwin ]; then
	install_binary
	exit 0
fi

if [ -n "$KEY_FILE" ]; then
	cp "$KEY_FILE" "$tmp/key.asc"
else
	fetch "$KEY_SOURCE" "$tmp/key.asc"
fi
verify_key "$tmp/key.asc"

case "$FAMILY" in
apt) configure_apt ;;
dnf) configure_dnf ;;
pacman) configure_pacman ;;
esac

if [ "$REPO_ONLY" = 1 ] || [ "$ROOT" != / ]; then
	log "repository configured from $BASE_URL"
	if [ "$ROOT" != / ]; then
		log "wrote files under $ROOT; --root does not install packages"
	else
		log "install with: $(hint)"
	fi
	exit 0
fi

install_package
if command -v paca >/dev/null 2>&1; then
	log "installed paca $(paca version 2>/dev/null || true)"
else
	log "installed paca"
fi
