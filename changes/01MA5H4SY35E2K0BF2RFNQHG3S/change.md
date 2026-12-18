---
title: "security: harden secret mounts, source state, cleanup and cache keys"
state: merged
author: keenan
base: main
head: 493ca5fb4cfc299eabbe783ccbe5eb7f62b0b41b
head_ref: fix/secret-mount-hardening
closes:
  - 01MA5GG7RFS4X2FR08W53KYF3F
created: 2026-12-18T21:32:48Z
merged_base: 5812ebb3bb5258577cbd2f8c7f264829e22455a4
merged_head: 493ca5fb4cfc299eabbe783ccbe5eb7f62b0b41b
merged_by: keenan
merged_at: 2026-12-18T21:33:58Z
---
Implements the secret-mount hardening requested in #207:

- Validate file/bare secret sources as regular, non-symlink files with owner-only permissions on Unix and an owner-only DACL on Windows.
- Reject secret targets that fall inside writable shares before staging; cover POSIX and Windows path containment.
- Keep secret source specs out of run.json and support --secret-file/stdin for run, create and build declarations; named runs store source specs in an owner-only file outside the run directory and fail clearly if it is missing on restart.
- Reconcile stale secret staging and orphaned source files during normal run/create/list paths while preserving gc dry-run behavior.
- Replace unkeyed build-cache secret digests with a per-host keyed HMAC over values resolved through secretstore (env, file, store and command sources), keeping fingerprints out of Pacafile.lock.

Verified with go test ./..., go vet on Windows and Linux, and cross-compiled Linux test binaries.
