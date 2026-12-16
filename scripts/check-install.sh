#!/bin/sh
# Check the one-command installer without a package manager.
#
# The script pins the release key's SHA-256 and fingerprint, so this check fails
# when either constant disagrees with packaging/keys/paca-release.asc. It then
# runs install.sh against temporary roots for the three Linux families and for
# macOS, and asserts the files it writes, that a second run changes nothing, and
# that bad input is refused. No network, root, or package manager is needed: the
# key is supplied with --key, --root implies --repo-only, and the macOS case fakes
# uname, curl, and brew with fixtures under a temporary directory.
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$ROOT"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' 0

fail() {
	printf 'check-install: %s\n' "$*" >&2
	exit 1
}

note() {
	printf 'check-install: %s\n' "$*"
}

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | awk '{print $1}'
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | awk '{print $1}'
	else
		fail "sha256sum or shasum is required"
	fi
}

[ -f packaging/install.sh ] || fail "packaging/install.sh is missing"
[ -x packaging/install.sh ] || fail "packaging/install.sh is not executable"
[ -f packaging/keys/paca-release.asc ] || fail "packaging/keys/paca-release.asc is missing"
for script in packaging/install.ps1 packaging/install-agent.ps1 packaging/uninstall-agent.ps1; do
	[ -s "$script" ] || fail "$script is missing or empty"
done
grep -q 'paca-windows-amd64.zip' packaging/install.ps1 || fail "install.ps1 does not name the Windows package"
grep -q 'SHA256SUMS' packaging/install.ps1 || fail "install.ps1 does not check SHA256SUMS"
grep -q 'paca-agent' packaging/install-agent.ps1 || fail "install-agent.ps1 does not name the agent"
grep -q 'paca-agent' packaging/uninstall-agent.ps1 || fail "uninstall-agent.ps1 does not name the agent"

sh -n packaging/install.sh || fail "packaging/install.sh has a syntax error"

pinned_sha=$(sed -n 's/^PACA_KEY_SHA256=//p' packaging/install.sh)
pinned_fpr=$(sed -n 's/^PACA_KEY_FPR=//p' packaging/install.sh)
[ -n "$pinned_sha" ] || fail "PACA_KEY_SHA256 is missing from packaging/install.sh"
[ -n "$pinned_fpr" ] || fail "PACA_KEY_FPR is missing from packaging/install.sh"

actual_sha=$(sha256 packaging/keys/paca-release.asc)
[ "$pinned_sha" = "$actual_sha" ] ||
	fail "PACA_KEY_SHA256 ($pinned_sha) does not match packaging/keys/paca-release.asc ($actual_sha)"

if command -v gpg >/dev/null 2>&1; then
	actual_fpr=$(gpg --batch --with-colons --import-options show-only \
		--import packaging/keys/paca-release.asc 2>/dev/null |
		awk -F: '$1 == "fpr" {print $10; exit}')
	[ "$pinned_fpr" = "$actual_fpr" ] ||
		fail "PACA_KEY_FPR ($pinned_fpr) does not match packaging/keys/paca-release.asc (${actual_fpr:-none})"
fi

make_root() { # name ID ID_LIKE
	root="$tmp/$1"
	mkdir -p "$root/etc"
	{
		printf 'ID=%s\n' "$2"
		if [ -n "${3:-}" ]; then
			printf 'ID_LIKE="%s"\n' "$3"
		fi
	} >"$root/etc/os-release"
	printf '%s\n' "$root"
}

run_install() { # root [extra arguments...]
	root=$1
	shift
	sh packaging/install.sh --root "$root" --key packaging/keys/paca-release.asc \
		--repo-only --yes "$@" >/dev/null
}

# Debian and Ubuntu use a signed-by keyring and a one-line source.
debian=$(make_root debian debian "")
run_install "$debian"
[ -f "$debian/etc/apt/keyrings/paca.asc" ] || fail "apt: keyring was not written"
[ -f "$debian/etc/apt/sources.list.d/paca.list" ] || fail "apt: source list was not written"
grep -q 'signed-by=/etc/apt/keyrings/paca.asc' "$debian/etc/apt/sources.list.d/paca.list" ||
	fail "apt: source list does not name the keyring"
grep -q '/channels/stable/apt \./' "$debian/etc/apt/sources.list.d/paca.list" ||
	fail "apt: source list does not name the stable apt tree"
run_install "$debian"
[ "$(wc -l <"$debian/etc/apt/sources.list.d/paca.list")" -eq 1 ] ||
	fail "apt: a second run rewrote the source list more than once"

ubuntu=$(make_root ubuntu ubuntu "debian")
run_install "$ubuntu"
[ -f "$ubuntu/etc/apt/sources.list.d/paca.list" ] || fail "ubuntu: apt was not detected from ID_LIKE"

# Fedora and its derivatives use an RPM repository file with both checks on.
fedora=$(make_root fedora fedora "")
run_install "$fedora"
repo="$fedora/etc/yum.repos.d/paca.repo"
[ -f "$repo" ] || fail "dnf: repository file was not written"
[ -f "$fedora/etc/pki/rpm-gpg/RPM-GPG-KEY-paca" ] || fail "dnf: key was not written"
grep -q '^baseurl=.*/channels/stable/yum/$' "$repo" || fail "dnf: baseurl is wrong"
grep -q '^gpgcheck=1$' "$repo" || fail "dnf: gpgcheck is not enabled"
grep -q '^repo_gpgcheck=1$' "$repo" || fail "dnf: repo_gpgcheck is not enabled"
grep -q '^gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-paca$' "$repo" || fail "dnf: gpgkey is wrong"
run_install "$fedora"

rocky=$(make_root rocky rocky "rhel centos fedora")
run_install "$rocky"
[ -f "$rocky/etc/yum.repos.d/paca.repo" ] || fail "rocky: dnf was not detected from ID_LIKE"

# Arch reads a section in pacman.conf and a keyring that was marked trusted.
arch=$(make_root arch arch "")
run_install "$arch"
conf="$arch/etc/pacman.conf"
[ -f "$conf" ] || fail "pacman: pacman.conf was not written"
grep -q '^\[paca\]$' "$conf" || fail "pacman: repository section is missing"
grep -Fq 'Server = https://rodent.software/paca/channels/stable/pacman/$arch' "$conf" ||
	fail "pacman: Server line is wrong"
grep -q '^SigLevel = Required DatabaseRequired$' "$conf" || fail "pacman: SigLevel is wrong"
run_install "$arch"
[ "$(grep -c '^\[paca\]$' "$conf" || true)" -eq 1 ] ||
	fail "pacman: a second run duplicated the repository section"

# --version replaces the channel with one release's artifact tree.
pinned=$(make_root pinned debian "")
run_install "$pinned" --version v0.2.0
grep -q '/releases/v0.2.0/artifacts/apt \./' "$pinned/etc/apt/sources.list.d/paca.list" ||
	fail "version: the pinned apt tree is wrong"

# --dry-run works without root and writes nothing.
plan=$(sh packaging/install.sh --dry-run)
printf '%s\n' "$plan" | grep -q 'would run:' || fail "dry-run: no install command in the plan"
printf '%s\n' "$plan" | grep -q 'detected ' || fail "dry-run: no detected distribution in the plan"
printf '%s\n' "$plan" | grep -q 'would follow channel stable' ||
	fail "dry-run: no channel in the plan"

plan=$(sh packaging/install.sh --dry-run --version v0.2.0)
printf '%s\n' "$plan" | grep -q 'would install release v0.2.0' ||
	fail "dry-run: the pinned release was not reported"

# A key that is not the release key is refused before anything is written.
bad=$(make_root bad debian "")
: >"$tmp/wrong-key.asc"
if sh packaging/install.sh --root "$bad" --key "$tmp/wrong-key.asc" --repo-only \
	>"$tmp/wrong-key.log" 2>&1; then
	fail "an empty key was accepted"
fi
grep -q 'checksum mismatch' "$tmp/wrong-key.log" || fail "a bad key did not report a checksum mismatch"
[ ! -e "$bad/etc/apt" ] || fail "a bad key still wrote apt configuration"

# macOS has no package manager, so the script installs the release binary itself
# after checking it against the release's SHA256SUMS. uname, curl and brew are
# faked from fixtures here, so the macOS path is exercised on Linux.
fakebin="$tmp/fakebin"
fixtures="$tmp/fixtures"
mkdir -p "$fakebin" "$fixtures"
cat >"$fakebin/uname" <<'EOF'
#!/bin/sh
case "$1" in
-m) printf '%s\n' "${FAKE_ARCH:-arm64}" ;;
-s) printf '%s\n' "${FAKE_OS:-Darwin}" ;;
*) exec /usr/bin/uname "$@" ;;
esac
EOF
cat >"$fakebin/curl" <<'EOF'
#!/bin/sh
out=
url=
while [ "$#" -gt 0 ]; do
	case "$1" in
	-o) out=$2; shift 2 ;;
	--retry | --retry-delay) shift 2 ;;
	-*) shift ;;
	*) url=$1; shift ;;
	esac
done
printf '%s\n' "$url" >>"$FAKE_LOG"
name=$(printf '%s' "$url" | sed 's|.*/||')
if [ -z "$out" ] || [ ! -f "$FAKE_FIXTURES/$name" ]; then
	exit 22
fi
cp "$FAKE_FIXTURES/$name" "$out"
EOF
cat >"$fakebin/brew" <<'EOF'
#!/bin/sh
exit "${FAKE_BREW_STATUS:-1}"
EOF
chmod +x "$fakebin/uname" "$fakebin/curl" "$fakebin/brew"

printf '#!/bin/sh\necho 0.0.0\n' >"$fixtures/paca-darwin-arm64"
printf '#!/bin/sh\necho 0.0.0\n' >"$fixtures/paca-darwin-amd64"
{
	printf '%s  %s\n' "$(sha256 "$fixtures/paca-darwin-arm64")" paca-darwin-arm64
	printf '%s  %s\n' "$(sha256 "$fixtures/paca-darwin-amd64")" paca-darwin-amd64
} >"$fixtures/SHA256SUMS.darwin"

FAKE_LOG="$tmp/curl.log"
FAKE_FIXTURES="$fixtures"
export FAKE_LOG FAKE_FIXTURES
mac_path=$PATH
PATH="$fakebin:$PATH"

# An --root install puts the arm64 asset where the root says, unchanged.
: >"$tmp/curl.log"
sh packaging/install.sh --root "$tmp/mac" >/dev/null
[ -x "$tmp/mac/usr/local/bin/paca" ] || fail "macOS: the binary was not installed under --root"
cmp -s "$fixtures/paca-darwin-arm64" "$tmp/mac/usr/local/bin/paca" ||
	fail "macOS: the installed binary is not the release asset"
grep -Fq '/channels/stable/paca-darwin-arm64' "$tmp/curl.log" ||
	fail "macOS: the arm64 asset was not downloaded"
grep -Fq '/channels/stable/SHA256SUMS.darwin' "$tmp/curl.log" ||
	fail "macOS: SHA256SUMS.darwin was not downloaded"

# An Intel Mac installs the darwin/amd64 asset.
: >"$tmp/curl.log"
FAKE_ARCH=x86_64 sh packaging/install.sh --root "$tmp/macintel" >/dev/null
[ -x "$tmp/macintel/usr/local/bin/paca" ] ||
	fail "macOS: the Intel binary was not installed under --root"
cmp -s "$fixtures/paca-darwin-amd64" "$tmp/macintel/usr/local/bin/paca" ||
	fail "macOS: Intel install did not use the amd64 asset"
grep -Fq '/channels/stable/paca-darwin-amd64' "$tmp/curl.log" ||
	fail "macOS: the amd64 asset was not downloaded"

# A release that carries one checksum list is accepted when the macOS-specific
# list is absent.
singlefixtures="$tmp/singlefixtures"
mkdir -p "$singlefixtures"
cp "$fixtures/paca-darwin-arm64" "$singlefixtures/"
cp "$fixtures/paca-darwin-amd64" "$singlefixtures/"
cp "$fixtures/SHA256SUMS.darwin" "$singlefixtures/SHA256SUMS"
FAKE_FIXTURES=$singlefixtures sh packaging/install.sh --root "$tmp/macsingle" >/dev/null
[ -x "$tmp/macsingle/usr/local/bin/paca" ] ||
	fail "macOS: a single-list release did not install"

# --version replaces the channel with one release's artifact tree.
: >"$tmp/curl.log"
sh packaging/install.sh --root "$tmp/macpin" --version v0.2.0 >/dev/null
grep -Fq '/releases/v0.2.0/artifacts/paca-darwin-arm64' "$tmp/curl.log" ||
	fail "macOS: the pinned release asset URL is wrong"

# --dry-run names the asset and the destination, and writes nothing.
plan=$(sh packaging/install.sh --dry-run)
printf '%s\n' "$plan" | grep -q 'would install paca-darwin-arm64 into' ||
	fail "macOS dry-run: the asset and destination are missing from the plan"
printf '%s\n' "$plan" | grep -q 'would check it against' ||
	fail "macOS dry-run: the checksum check is missing from the plan"
plan=$(sh packaging/install.sh --dry-run --repo-only)
printf '%s\n' "$plan" | grep -q 'would refuse --repo-only' ||
	fail "macOS dry-run: --repo-only was not reported as refused"

# A release that serves a different binary is refused before it is installed.
badfixtures="$tmp/badfixtures"
mkdir -p "$badfixtures"
cp "$fixtures/paca-darwin-arm64" "$badfixtures/"
printf '%064d  paca-darwin-arm64\n' 0 >"$badfixtures/SHA256SUMS.darwin"
if FAKE_FIXTURES=$badfixtures sh packaging/install.sh --root "$tmp/macbad" \
	>"$tmp/macbad.log" 2>&1; then
	fail "macOS: a mismatched checksum was accepted"
fi
grep -q 'checksum mismatch' "$tmp/macbad.log" || fail "macOS: a bad checksum did not say so"
[ ! -e "$tmp/macbad/usr/local/bin/paca" ] || fail "macOS: a bad checksum still installed the binary"

# There is no repository to configure on macOS.
if sh packaging/install.sh --root "$tmp/macrepo" --repo-only \
	>"$tmp/macrepo.log" 2>&1; then
	fail "macOS: --repo-only was accepted"
fi
grep -q 'configures a package manager' "$tmp/macrepo.log" ||
	fail "macOS: --repo-only did not explain itself"

# A Homebrew copy owns the binary; the plan says so and an install refuses.
plan=$(FAKE_BREW_STATUS=0 sh packaging/install.sh --dry-run)
printf '%s\n' "$plan" | grep -q 'leave the Homebrew installation alone' ||
	fail "macOS: a Homebrew copy is missing from the plan"
if [ "$(id -u)" -ne 0 ]; then
	home="$tmp/home"
	mkdir -p "$home"
	if HOME=$home FAKE_BREW_STATUS=0 sh packaging/install.sh \
		>"$tmp/brew.log" 2>&1; then
		fail "macOS: a Homebrew-managed paca was installed over"
	fi
	grep -q 'installed by Homebrew' "$tmp/brew.log" ||
		fail "macOS: a Homebrew-managed paca did not say so"
	[ ! -e "$home/.local/bin/paca" ] || fail "macOS: a Homebrew-managed paca still wrote a binary"

	# Without root and without Homebrew, the install is for that account.
	: >"$tmp/curl.log"
	HOME=$home sh packaging/install.sh >/dev/null
	[ -x "$home/.local/bin/paca" ] || fail "macOS: a user install did not land in ~/.local/bin"
fi

# Unsupported operating systems are refused rather than guessed at.
if FAKE_OS=FreeBSD sh packaging/install.sh --dry-run >"$tmp/os.log" 2>&1; then
	fail "an unsupported operating system was accepted"
fi
grep -q 'unsupported operating system' "$tmp/os.log" ||
	fail "an unsupported operating system did not say so"

# Back to the real uname for the Linux cases below.
PATH=$mac_path

# Unsupported distributions and invalid options fail with a clear message.
other=$(make_root other gentoo "")
if sh packaging/install.sh --root "$other" --key packaging/keys/paca-release.asc \
	--repo-only >"$tmp/other.log" 2>&1; then
	fail "an unsupported distribution was accepted"
fi
grep -q 'unsupported distribution' "$tmp/other.log" || fail "an unsupported distribution did not say so"

if sh packaging/install.sh --dry-run --channel '../bad' >"$tmp/channel.log" 2>&1; then
	fail "an invalid channel name was accepted"
fi
grep -q 'invalid channel name' "$tmp/channel.log" || fail "an invalid channel name did not say so"

sh packaging/install.sh --help >/dev/null || fail "--help failed"

note "install script checks passed"
