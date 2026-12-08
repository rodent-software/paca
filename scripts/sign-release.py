#!/usr/bin/env python3
"""Sign a release's packages and the repositories that carry them.

This script adds the signatures apt and dnf check to a release tree:

    python3 scripts/sign-release.py packages   --dist dist
    # build apt/ and yum/ from the signed packages
    python3 scripts/sign-release.py repositories --dist dist
    # write SHA256SUMS
    python3 scripts/sign-release.py sums         --dist dist

The private key arrives as the `RELEASE_GPG_KEY` secret, armored. The script
imports it into a temporary GnuPG home, signs, verifies what it signed, exports
the public key beside the repository, and removes the key material before it
exits. `--key-file` does the same from a path, for local testing.

What is signed, and why:

- the RPM packages, because dnf checks each package's signature when
  `gpgcheck=1`;
- the Arch packages, as a detached `.sig` beside each package, because pacman
  checks it with `SigLevel = Required`;
- the apt metadata (`InRelease` and `Release.gpg`), because apt verifies the
  `Release` file and the hashes in it authenticate every `.deb` it lists. dpkg
  does not check a signature on an individual `.deb`, so signing those files
  would be a check nobody performs;
- the RPM repository metadata (`repomd.xml.asc`), because dnf verifies it when
  `repo_gpgcheck=1`;
- the pacman databases (`paca.db` and `paca.files`), because pacman verifies
  them with `DatabaseRequired`;
- `SHA256SUMS`, so a direct download can be authenticated without the
  repository;
- the public key is published as `apt/paca.gpg`, `yum/RPM-GPG-KEY-paca`, and
  `paca-release-key.asc`, with its fingerprint in `paca-release-key.fingerprint`.
  The armored copies are `packaging/keys/paca-release.asc` verbatim, so
  `packaging/install.sh` can pin that file's SHA-256 as well as the fingerprint.

Signatures carry the tag commit time (`--epoch`) rather than the build clock, so
rebuilding one tag produces the same signed files. GnuPG refuses a signature
time before the key was created, so the time used is the later of the two; that
is also the value both signing tools are given, including `rpmsign` through its
`%_gpg_sign_cmd_extra_args` macro. A key that has expired at that time is an
error: rotate the key rather than sign with it.

The public key must be committed at `packaging/keys/paca-release.asc`, and the
secret must produce the same fingerprint. A missing key, a rotated key, or a
stale committed key fails here instead of publishing signatures that no
documented key verifies.
"""

import argparse
import os
import shutil
import subprocess
import sys
import tempfile
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
COMMITTED_KEY = ROOT / "packaging" / "keys" / "paca-release.asc"
GPG = "gpg"


def run(cmd: list[str], capture: bool = False) -> subprocess.CompletedProcess:
    return subprocess.run(cmd, check=True, text=True, capture_output=capture)


def run_bytes(cmd: list[str]) -> bytes:
    return subprocess.run(cmd, check=True, capture_output=True).stdout


def gpg(home: Path, *args: str, capture: bool = False) -> subprocess.CompletedProcess:
    return run([GPG, "--batch", "--no-tty", "--homedir", str(home), *args], capture=capture)


def read_key(args: argparse.Namespace) -> str | None:
    # VOLE_EVENT is the forge's variable, set for every job in this repository
    # too; it says a runner (not a developer's shell) queued the build.
    if args.key_file:
        try:
            return Path(args.key_file).read_text(encoding="utf-8")
        except OSError as err:
            sys.exit(f"cannot read the signing key: {err}")
    key = os.environ.get("RELEASE_GPG_KEY", "")
    if key.strip():
        return key
    if args.allow_missing_key and not os.environ.get("VOLE_EVENT"):
        # A local run is a build check, not a publication. A pushed tag has an
        # event and must sign: an unsigned release is the failure this change
        # exists to prevent.
        print("RELEASE_GPG_KEY is not set; this local run leaves the release tree unsigned", file=sys.stderr)
        return None
    sys.exit(
        "RELEASE_GPG_KEY is not set: store the armored private release key as a "
        "repository secret (see RELEASING.md)"
    )


def import_key(home: Path, key: str) -> None:
    path = home / "release-key.asc"
    path.write_text(key if key.endswith("\n") else key + "\n", encoding="utf-8")
    path.chmod(0o600)
    try:
        gpg(home, "--import", str(path))
    finally:
        path.unlink()


def secret_key(home: Path, wanted: str | None) -> tuple[str, int, int]:
    """Return the fingerprint, creation time, and expiry of the signing key."""
    out = gpg(home, "--with-colons", "--list-secret-keys", capture=True).stdout
    keys, current = [], None
    for line in out.splitlines():
        fields = line.split(":")
        if fields[0] == "sec":
            current = {"created": int(fields[5]), "expires": int(fields[6] or 0), "fingerprint": ""}
            keys.append(current)
        elif fields[0] == "fpr" and current is not None and not current["fingerprint"]:
            current["fingerprint"] = fields[9]
    if wanted:
        keys = [
            key
            for key in keys
            if wanted.lower() in key["fingerprint"].lower() or wanted.lower() == key["fingerprint"][-16:].lower()
        ]
    if not keys:
        sys.exit("the signing key file has no secret key" + (f" matching {wanted}" if wanted else ""))
    if len(keys) > 1:
        sys.exit(
            "the signing key file holds more than one secret key; keep only the release key "
            "in the secret or name it with --key"
        )
    key = keys[0]
    if not key["fingerprint"]:
        sys.exit("cannot read the signing key's fingerprint")
    return key["fingerprint"], key["created"], key["expires"]


def signing_time(epoch: int, created: int, expires: int, fingerprint: str) -> int:
    """The signature time, pinned to the tag but never before the key existed."""
    when = max(epoch, created)
    if expires:
        expired = time.strftime("%Y-%m-%d", time.gmtime(expires))
        # A signature made with a fake clock before expiry is still rejected by a
        # client whose clock says the key has expired, so check both clocks.
        if time.time() > expires or when > expires:
            sys.exit(
                f"the release key {fingerprint} expired at {expired}; rotate it before signing a release"
            )
    return when


def verify(home: Path, signature: Path, data: Path | None = None) -> None:
    args = ["--verify", str(signature)] + ([str(data)] if data else [])
    gpg(home, *args)


def check_committed_key(home: Path, fingerprint: str) -> None:
    if not COMMITTED_KEY.is_file():
        sys.exit(
            f"{COMMITTED_KEY.relative_to(ROOT)} is missing: commit the public release key "
            "before signing, so clients can compare the fingerprint through Git"
        )
    out = gpg(
        home,
        "--with-colons",
        "--import-options", "show-only",
        "--import", str(COMMITTED_KEY),
        capture=True,
    ).stdout
    fingerprints = [line.split(":")[9] for line in out.splitlines() if line.startswith("fpr:")]
    if not fingerprints:
        sys.exit(f"cannot read a fingerprint from {COMMITTED_KEY.relative_to(ROOT)}")
    if fingerprints[0].upper() != fingerprint.upper():
        sys.exit(
            f"the signing key {fingerprint} does not match "
            f"{COMMITTED_KEY.relative_to(ROOT)} ({fingerprints[0]}); "
            "publish the new key in the same change that rotates the secret"
        )


def sign_packages(dist: Path, home: Path, fingerprint: str, when: int) -> None:
    packages = sorted(dist.glob("paca-*.rpm"))
    if not packages:
        sys.exit(f"no RPM packages to sign in {dist}")
    if shutil.which("rpm") is None:
        sys.exit("rpm is not installed; the workflow images carry the rpm package that provides rpmsign")
    run(
        [
            "rpm", "--addsign",
            "--define", f"_gpg_name {fingerprint}",
            "--define", f"_gpg_path {home}",
            "--define", "__gpg /usr/bin/gpg",
            # rpmsign asks gpg to sign a detached header/payload signature; this
            # is where the tag time reaches gpg so a rebuild is byte-identical.
            "--define", f"_gpg_sign_cmd_extra_args --faked-system-time {when}",
            *[str(package) for package in packages],
        ]
    )
    for package in packages:
        # A V4 RPM keeps its signature in the immutable header, so SIGPGP and
        # SIGGPG are empty even though the package is signed. Check the header
        # tags rpm 4.16+ actually writes.
        signature = run(
            [
                "rpm", "-qp",
                "--qf", "%{RSAHEADER:pgpsig}|%{DSAHEADER:pgpsig}|%{SIGPGP:pgpsig}|%{SIGGPG:pgpsig}",
                str(package),
            ],
            capture=True,
        ).stdout.strip()
        if not signature or all(part == "(none)" for part in signature.split("|")):
            sys.exit(f"{package} is still unsigned after rpm --addsign")

    # An Arch package carries a detached .sig beside it rather than a signature
    # inside the archive. repo-add records that signature in %PGPSIG%, and pacman
    # checks it when the package is downloaded.
    arch_packages = sorted(dist.glob("paca-*.pkg.tar.zst"))
    if not arch_packages:
        sys.exit(f"no Arch packages to sign in {dist}")
    for package in arch_packages:
        signature = package.with_name(package.name + ".sig")
        gpg(home, "--yes", "--faked-system-time", str(when), "--local-user", fingerprint,
            "--detach-sign", "--output", str(signature), str(package))
        verify(home, signature, package)


def sign_repositories(dist: Path, home: Path, fingerprint: str, when: int,
                      committed: bool = False) -> None:
    release = dist / "apt" / "Release"
    repomd = dist / "yum" / "repodata" / "repomd.xml"
    for required in (release, repomd):
        if not required.is_file():
            sys.exit(f"{required} is missing; build the repositories before signing them")

    pacman_dirs = sorted(directory for directory in (dist / "pacman").glob("*") if directory.is_dir())
    if not pacman_dirs:
        sys.exit(f"no pacman repositories in {dist}")
    for directory in pacman_dirs:
        for name in ("paca.db", "paca.files"):
            if not (directory / name).is_file():
                sys.exit(f"{directory / name} is missing; build the pacman repository before signing it")

    inrelease = release.with_name("InRelease")
    release_gpg = release.with_name("Release.gpg")
    repomd_sig = repomd.with_name("repomd.xml.asc")

    gpg(home, "--yes", "--faked-system-time", str(when), "--local-user", fingerprint,
        "--armor", "--clearsign", "--output", str(inrelease), str(release))
    gpg(home, "--yes", "--faked-system-time", str(when), "--local-user", fingerprint,
        "--armor", "--detach-sign", "--output", str(release_gpg), str(release))
    gpg(home, "--yes", "--faked-system-time", str(when), "--local-user", fingerprint,
        "--armor", "--detach-sign", "--output", str(repomd_sig), str(repomd))

    verify(home, inrelease)
    verify(home, release_gpg, release)
    verify(home, repomd_sig, repomd)

    # Pacman database signatures are detached binary files named after the
    # database. SigLevel = Required DatabaseRequired checks both.
    for directory in pacman_dirs:
        # The database's %PGPSIG% comes from the package signature repo-add read.
        # A release must not publish a database whose packages are unsigned.
        for package in sorted(directory.glob("*.pkg.tar.zst")):
            signature = package.with_name(package.name + ".sig")
            if not signature.is_file():
                sys.exit(f"{package} has no signature; sign the packages before signing the pacman database")
            verify(home, signature, package)
        for name in ("paca.db", "paca.files"):
            path = directory / name
            signature = path.with_name(name + ".sig")
            gpg(home, "--yes", "--faked-system-time", str(when), "--local-user", fingerprint,
                "--detach-sign", "--output", str(signature), str(path))
            verify(home, signature, path)

    # apt wants a keyring file, not armored text, in signed-by=. dnf and the
    # release page are easier to read armored, so both forms are published. The
    # real release publishes the committed key verbatim: install.sh pins that
    # file's SHA-256, so a fresh export with different armor would break the pin.
    # A local --key-file is a test key and is exported from the temporary home.
    binary = run_bytes([GPG, "--batch", "--no-tty", "--homedir", str(home), "--export", fingerprint])
    if committed:
        armored = COMMITTED_KEY.read_text(encoding="utf-8")
        if not armored.endswith("\n"):
            armored += "\n"
    else:
        armored = gpg(home, "--armor", "--export", fingerprint, capture=True).stdout
    (dist / "apt" / "paca.gpg").write_bytes(binary)
    (dist / "yum" / "RPM-GPG-KEY-paca").write_text(armored, encoding="utf-8")
    (dist / "paca-release-key.asc").write_text(armored, encoding="utf-8")
    (dist / "paca-release-key.fingerprint").write_text(fingerprint.upper() + "\n", encoding="utf-8")


def sign_sums(dist: Path, home: Path, fingerprint: str, when: int, sums_name: str) -> None:
    sums = dist / sums_name
    if not sums.is_file():
        sys.exit(f"{sums} is missing; write the checksums before signing them")
    signature = dist / (sums_name + ".asc")
    gpg(home, "--yes", "--faked-system-time", str(when), "--local-user", fingerprint,
        "--armor", "--detach-sign", "--output", str(signature), str(sums))
    verify(home, signature, sums)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    subparsers = parser.add_subparsers(dest="command", required=True)
    for name, text in (
        ("packages", "sign the RPM and Arch packages in the release tree"),
        ("repositories", "sign apt, yum, and pacman metadata and export the public key"),
        ("sums", "sign SHA256SUMS"),
    ):
        sub = subparsers.add_parser(name, help=text)
        sub.add_argument("--dist", default="dist", help="release tree (default: dist)")
        sub.add_argument(
            "--epoch",
            type=int,
            default=int(os.environ.get("SOURCE_DATE_EPOCH") or time.time()),
            help="tag commit time in seconds (default: SOURCE_DATE_EPOCH, else the clock)",
        )
        sub.add_argument("--key", help="fingerprint of the secret key to use when the file holds more than one")
        sub.add_argument("--key-file", help="read the armored private key from this file instead of RELEASE_GPG_KEY")
        sub.add_argument(
            "--sums-name",
            default="SHA256SUMS",
            help="checksum file to sign for the sums command (default: SHA256SUMS)",
        )
        sub.add_argument(
            "--allow-missing-key",
            action="store_true",
            help="a local run (no VOLE_EVENT) may continue unsigned when RELEASE_GPG_KEY is unset",
        )
    args = parser.parse_args()

    dist = Path(args.dist).resolve()
    if not dist.is_dir():
        sys.exit(f"{args.dist} is not a directory")
    key = read_key(args)
    if key is None:
        return
    with tempfile.TemporaryDirectory(prefix="paca-sign-") as temporary:
        home = Path(temporary)
        home.chmod(0o700)
        try:
            import_key(home, key)
            fingerprint, created, expires = secret_key(home, args.key)
            # A key file is a local test key; the committed public key describes
            # the repository's release key, which the secret must match.
            if not args.key_file:
                check_committed_key(home, fingerprint)
            when = signing_time(args.epoch, created, expires, fingerprint)
            print(f"signing with {fingerprint} at {time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime(when))}")
            if args.command == "packages":
                sign_packages(dist, home, fingerprint, when)
            elif args.command == "repositories":
                sign_repositories(dist, home, fingerprint, when, committed=not args.key_file)
            else:
                sign_sums(dist, home, fingerprint, when, args.sums_name)
        finally:
            gpgconf = shutil.which("gpgconf")
            if gpgconf:
                subprocess.run([gpgconf, "--homedir", str(home), "--kill", "all"], check=False,
                               stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


if __name__ == "__main__":
    main()
