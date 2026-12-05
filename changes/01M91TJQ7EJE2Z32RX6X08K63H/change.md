---
title: "R3: opt-in live host directory shares over virtiofs"
state: merged
author: keenan
base: main
head: 4db7607e4e96911dde484463e2d2a74f0a554711
head_ref: oci/r3-shares
created: 2026-12-05T00:45:02Z
merged_base: 6dd04041bb2e41015e85f1124fccf69b2af25050
merged_head: 4db7607e4e96911dde484463e2d2a74f0a554711
merged_by: keenan
merged_at: 2026-12-05T00:46:50Z
---
R3, final piece: opt-in live host directory shares, without copy-in.

What changed:
- **`paca create --share <host-dir>[:<tag>][:ro]`** (repeatable). At boot the VM
  config gets a `VZVirtioFileSystemDeviceConfiguration` per share with a
  `VZSingleDirectoryShare`/`VZSharedDirectory`. This has to happen before boot,
  so shares are a create-time option rather than something `exec` can add.
- The agent mounts each tag at `/Volumes/paca/<tag>` using the guest's
  `mount_virtiofs`. Tags default to the directory name, are validated, capped at
  32 chars, and must be unique per run. `ro` sets VZ's readOnly flag and mounts
  with `-r`.
- Shares are recorded in `run.json`; `create` prints what was mounted. Mount
  failures use the same warning channel as publish failures.
- The mount exec uses a fresh agent connection (the agent serves one request per
  connection) and runs even if the network setup failed, since virtiofs does not
  need the guest network.
- Tests: default tag, explicit tag, empty tag + ro, relative-path rejection,
  invalid-tag rejection.

Evidence on `tahoe-base`:
- Host created `/tmp/pacashare/b.txt` while the guest was running; the guest
  read it immediately.
- Guest wrote `c.txt` into the share; it appeared on the host.
- Two shares on one run mounted at `/Volumes/paca/pacashare` and
  `/Volumes/paca/extra`; both readable.
- The `ro` share rejected writes with "Read-only file system".
- `swift test` passes.

Trade-off, deliberately kept: this is the existing virtiofs path, so it is the
slow option from the M0 probes; copy-in remains the default for build-style I/O.
Shares are for live edit/watch workflows.

This completes R3 (copy-in/out, deterministic networking, publish, shares). The
next item is R4: choosing and prototyping the OCI contract surface.
