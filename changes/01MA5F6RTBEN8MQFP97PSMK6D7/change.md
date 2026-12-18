---
title: "secretstore: add host secret store and read-only secret mounts"
state: merged
author: keenan
base: main
head: 5812ebb3bb5258577cbd2f8c7f264829e22455a4
head_ref: secret-mounts
closes:
  - 01MA52KEMRK1DN5AR6Y08PRFPQ
created: 2026-12-18T20:58:56Z
merged_base: 781145719a56c69cf145ed3d078e384b43d5152a
merged_head: 5812ebb3bb5258577cbd2f8c7f264829e22455a4
merged_by: keenan
merged_at: 2026-12-18T21:08:43Z
---
Adds a host-side secret store, host secret providers and read-only secret
mounts for runs, named VMs and Pacafile build steps.

## What changed

- `internal/secretstore`: `Store` abstraction with macOS Keychain (`security`),
  Linux Secret Service (`secret-tool`), Windows Credential Manager
  (`CredWrite`/`CredRead`) and a permission-protected file fallback (`0700`
  directory, `0600` files, atomic writes). `Open` selects via
  `PACA_SECRET_STORE=auto|file|keychain|secret-service|credential-manager`.
- Host providers: `store:<name>`, `env:<VAR>`, `file:<path>`,
  `command:<command>` and legacy bare file paths. Command values are captured
  from stdout with a timeout and errors do not echo command stderr or values.
- CLI: `paca secret set <name>` (stdin/prompt only), `paca secret ls`, and
  `paca secret rm <name>`.
- Runtime mounts: `--secret <id>=<source>[,target=<guest-path>]` on `run` and
  `create`. Secrets are also declared in `run.json` as ID/source/target only;
  values are resolved on the host each start into a `0700`/`0600` staging tree
  outside the run directory, mounted read-only through the existing share
  transports, and linked at the configured target. Default targets are
  `/run/secrets/<id>` for Linux/macOS guests and `C:\paca\secrets\<id>` for
  Windows guests.
- Cleanup and lifecycle: stop removes the in-guest target links and host
  staging; `paca gc` cleans stale staging; restart re-resolves values for
  rotation. Secret mounts are rejected with `--pool`, `--snapshot`, and cache
  snapshot restores.
- Image/build exclusion: Linux KVM/VZ rootfs exports and Linux HCS commits
  exclude all non-root shares, the hidden `/paca/secrets` tree, and every
  configured secret target. Host staging is outside the run directory so
  snapshots of the run directory cannot capture it. Linux rootfs-copy commits
  clean target symlinks and the hidden tree after stopping.
- Pacafile builds: declared `build.secrets` are supplied to the build VM as
  runtime secret mounts; the old copy-into-guest staging is replaced with a
  validation no-op so values are not written into the step rootfs. Steps with
  secrets remain non-cacheable.
- Docs: new `docs/secrets.md`, CLI/Pacafile/nav updates. Documents that guests
  can read mounted secrets by design and access control inside the guest is the
  user's responsibility.

## Validation

- `go test ./...`
- `go vet ./...`
- `GOOS=windows go build ./...`
- `GOOS=linux go build ./...`
- `GOOS=windows go test -c` for `internal/runtime`, `internal/build`,
  `internal/secretstore`
- `GOOS=linux go test -c` for `internal/runtime`, `internal/build`,
  `internal/secretstore`
- `git diff --check`

Closes #194.
