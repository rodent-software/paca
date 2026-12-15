---
title: "Windows HCS: opt-in vTPM guests"
state: merged
author: keenan
base: main
head: 61dda5c64a6409645db05cf44744421614b3267b
head_ref: windows-vtpm
created: 2026-12-15T20:52:35Z
merged_base: 976a78655273153c24b527cf4ce8234a4aaeaf86
merged_head: 61dda5c64a6409645db05cf44744421614b3267b
merged_by: keenan
merged_at: 2026-12-15T20:52:54Z
---
Implements #115: opt-in HCS vTPM via --vtpm, image config --vtpm (import/prepare), and Pacafile build.vtpm; per-run empty VMGS fixture + non-elevated runtime state API (no elevation needed); HCS GuestState/SecuritySettings with BootThis/Memory.Backing omitted for vTPM on build 26300; per-run state files removed with run; rejects snapshot/pool/cache combinations pre-boot; builder records vtpm=true and disables step cache for vTPM; capabilities vtpm=true; tests and docs. Live verified TPM 2.0 + Secure Boot from guest on run/create/image-config/builder, cleanup leaves zero HCS systems/state files/registry.
