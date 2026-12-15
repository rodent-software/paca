---
title: "Windows HCS: image commit and Pacafile builder"
state: merged
author: keenan
base: main
head: 09ca6675cadbd22c6aa4f89a279e82bb11e5583c
head_ref: windows-hcs-builder
created: 2026-12-15T17:03:59Z
merged_base: 0b9a3582814035d98f9e53b0b696f9f0daf910eb
merged_head: 09ca6675cadbd22c6aa4f89a279e82bb11e5583c
merged_by: keenan
merged_at: 2026-12-15T17:04:12Z
---
Implements the Windows commit and Pacafile builder path for #70 (01M9706QFYMRGE6RC025C0T42X).

- paca image commit flushes the guest filesystem, stops the run, and flattens the differencing VHDX into a standalone image without mutating the sealed base.
- Windows Pacafile builder supports run/copy/env/cwd/secrets, declared caches copied in/out through the agent, digest-pinned bases, artifact save/push and Pacafile.lock provenance.
- Unsupported Windows builder steps and hosts fail before boot with clear errors.
- Build VM daemon watches the builder process so a killed build stops its HCS VM; gc removes the orphan directory.
- Adds docs/windows.md base-image and builder runbook, examples/windows/Pacafile, and Windows resolve/host checks.
- Skips POSIX-only rootfs import assertions on Windows so go test ./... passes on the Windows host.

Verified on Windows 11 build 26300 with the prepared Windows 11 Enterprise Eval VHDX:
- Full Pacafile build succeeded (~3m30s including 16 GiB VHDX flatten + artifact save), produced bootable output; pulled artifact booted and read the files written by copy/run/env steps (32s cold boot).
- Secret file present for its step and absent afterwards; declared cache copied out and back in; failed step left no runs or HCS systems; killed build left no HCS system and gc removed the orphan run dir.
- go test ./... and go vet ./... pass on the Windows host; Linux cross-build passes.
