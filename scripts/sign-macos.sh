#!/bin/sh
# Sign files with a temporary keychain built from Vole secrets.
#
# The certificate and password are never arguments and never files in the
# checkout. Vole writes them into the guest's secrets file, which every step
# sources before this script runs:
#
#   MACOS_CERTIFICATE_P12       base64 of a .p12 containing the signing key
#   MACOS_CERTIFICATE_PASSWORD  the .p12 password
#   MACOS_KEYCHAIN_PASSWORD     optional; generated when unset
#
#   scripts/sign-macos.sh "Developer ID Application: Example (TEAMID)" \
#       dist/Hello.app dist/Hello.pkg
#
# The keychain is unlocked only for this process, added to the user search list,
# and deleted on every exit path. Use this inside the macOS guest; it does not
# put the identity in the login keychain.
set -eu

if [ "$#" -lt 2 ]; then
  echo "usage: $0 <identity> <file>..." >&2
  exit 2
fi
identity=$1
shift

: "${MACOS_CERTIFICATE_P12:?MACOS_CERTIFICATE_P12 is not set}"
: "${MACOS_CERTIFICATE_PASSWORD:?MACOS_CERTIFICATE_PASSWORD is not set}"
if [ -n "${MACOS_KEYCHAIN_PASSWORD:-}" ]; then
  keychain_password=$MACOS_KEYCHAIN_PASSWORD
else
  keychain_password=$(openssl rand -hex 24)
fi

tmp=$(mktemp -d "${TMPDIR:-/tmp}/paca-sign.XXXXXX")
keychain="$tmp/signing.keychain-db"
old_list="$tmp/keychains"
security list-keychains -d user | tr -d '"' > "$old_list" || true
# The p12 file and passwords are only ever in this directory, which the trap
# removes. Do not write them to the checkout or to a cache path.
umask 077

cleanup() {
  security delete-keychain "$keychain" >/dev/null 2>&1 || true
  if [ -s "$old_list" ]; then
    # shellcheck disable=SC2046
    security list-keychains -d user -s $(cat "$old_list") >/dev/null 2>&1 || true
  fi
  rm -rf "$tmp"
}
trap cleanup EXIT HUP INT TERM

printf '%s' "$MACOS_CERTIFICATE_P12" | base64 -D > "$tmp/certificate.p12"
security create-keychain -p "$keychain_password" "$keychain"
security set-keychain-settings -lut 21600 "$keychain"
security unlock-keychain -p "$keychain_password" "$keychain"
security import "$tmp/certificate.p12" -k "$keychain" \
  -P "$MACOS_CERTIFICATE_PASSWORD" -T /usr/bin/codesign
# Without the partition list, codesign can see the identity but cannot use its
# private key in a non-interactive runner.
security set-key-partition-list -S apple-tool:,apple:,codesign: \
  -s -k "$keychain_password" "$keychain" >/dev/null
security list-keychains -d user -s "$keychain" $(cat "$old_list") >/dev/null

for file in "$@"; do
  codesign --force --timestamp --options runtime \
    --keychain "$keychain" --sign "$identity" "$file"
done
