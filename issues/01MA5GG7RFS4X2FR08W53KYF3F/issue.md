---
title: "security: harden secret mount source handling, target placement, state, cleanup and build fingerprints"
state: closed
author: keenan
created: 2026-12-18T21:21:34Z
---
## Context

The host secret store and read-only secret mounts are a good foundation. Vole is exploring using them for CI jobs and local workflow runs (https://rodent.software/vole/issues/496). Before wider use, the following Paca-side hardening changes would close gaps that the current mount model does not address.

These are security/robustness improvements, not a request to change the mount contract or replace the host secret store.

## Requested changes

### 1. Validate host secret sources before mounting

`internal/secretstore/secretstore.go` currently uses `os.ReadFile` for `file:` and bare-path sources, which follows symlinks and accepts any file mode. A caller mistake or a compromised path could pass a symlink or a group/world-readable file as a secret.

- Require a regular file (reject directories, FIFOs, devices, etc.).
- Open with no-follow semantics (e.g. `O_NOFOLLOW` on Unix) so a symlink cannot be raced or substituted.
- On Unix, require owner-only permissions (`0600` file in a `0700` directory, or at minimum reject group/world access) and fail closed with a clear error.
- On Windows, verify the file is protected by an owner-only ACL.
- Keep error messages free of source contents.

Acceptance: tests cover symlink, non-regular file, group/world-readable file, missing file, and allowed `0600` file on Unix; equivalent ACL coverage where testable on Windows.

### 2. Keep secret targets out of writable host shares

`installSecretTargets` creates a symlink or bind mount at the configured target from inside the guest. When a target is inside a writable `--share` (for example `/run/vole/secrets.env` while `/run/vole` is a writable share), Paca writes a symlink into the host-backed shared directory. The guest can also unlink or replace the target entry, and the host directory is coupled to a secret path.

- Reject secret targets that fall inside a writable `--share` mount, or
- mount secret targets in a Paca-owned read-only namespace / guest-only directory so nothing is written into a host-backed share.

Acceptance: a target under a writable share is rejected or handled without modifying the host share; tests cover POSIX and Windows target placement.

### 3. Do not persist secret source specs in world-readable state or argv

`--secret id=file:/path` puts the source specification in the process list, and `run.json` stores `SecretSpec.Source` in run state (currently written mode `0644` by `run.SaveAt`). For `command:<...>`, the source spec can itself contain sensitive command text.

- Support passing secret declarations through a manifest/file descriptor or stdin so source specifications do not need to appear in argv/process lists.
- Store only the secret ID, target, and staged path in run state, or keep any persisted source specification in an owner-only (`0600`) file outside the run directory. Do not persist raw `command:` text in `run.json`.
- Make the named-run restart behavior explicit if the original source spec is no longer persisted.

Acceptance: secret source specs are not visible to other host users in process arguments or logs; `run.json` and other run metadata contain no raw secret source/command text (or are owner-only and documented); sensitive values still never appear in state.

### 4. Make stale staging cleanup part of normal reconciliation

`paca gc` already cleans stale `secret-mounts` directories, and stop/rm removes staging. Extend this so a killed host process or runner restart does not require an operator to remember `paca gc`: run stale-staging cleanup during normal startup/reconciliation as well, while preserving the existing dry-run/gc behavior.

Acceptance: simulated crash leaves staging removed on next startup/reconcile or gc; existing gc tests continue to pass; cleanup is covered on Linux, macOS, and Windows.

### 5. Key or avoid secret value fingerprints in build cache metadata

`internal/build/build_cache_key.go` computes `secretFingerprint` as an unkeyed digest of the raw secret bytes (`artifact.FromBytes(value)`). If cache manifests are retained on the runner, low-entropy secrets can be guessed offline from the cache metadata. Also, `secretFingerprint` currently handles only `env:` and file sources; `store:` and `command:` sources are treated as file paths, so build cache keys can fail or misrepresent those sources.

- Derive build cache fingerprints from a per-host keyed HMAC (or avoid persisting secret-content-derived digests).
- Handle `store:` and `command:` consistently with `secretstore.Resolve` in cache-key computation.
- Do not write secret fingerprints into `Pacafile.lock` or other user-visible files.

Acceptance: build cache keys still change when a secret changes, do not contain reusable plaintext-derived hashes in persistent metadata, and tests cover `env:`, `file:`, `store:`, and `command:` sources.

## Out of scope

- Per-secret `uid`/`gid`/`mode` or per-step secret scoping: these only provide meaningful isolation if the workload is not running as root/Administrator, which is a separate execution-model change (Vole currently runs Linux steps as root and macOS steps as admin).
- Post-claim secret mounts for warm pools/snapshots; keeping those rejected is appropriate for now.
- Redacting job or build stdout/stderr; that remains the caller's responsibility.
