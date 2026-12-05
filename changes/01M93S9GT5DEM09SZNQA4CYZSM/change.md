---
title: "Plan the Go port and Hyper-V backend"
state: merged
author: keenan
base: main
head: 895e58c8cfe99f0b8e48b479033a075af1cc31b6
head_ref: docs/port-to-go
created: 2026-12-05T19:01:01Z
merged_base: db431bf89d6e81717539e7eef55e313aaa831b52
merged_head: 895e58c8cfe99f0b8e48b479033a075af1cc31b6
merged_by: keenan
merged_at: 2026-12-05T19:28:29Z
---
Write down the scope change.

`docs/port-to-go.md` records the decisions we just settled:

- Go host and guest agents; one binary per host OS, built from one tree.
- macOS keeps VZ through Go/cgo; Windows uses Hyper-V and Windows guests only.
- Hyper-V lifecycle is a narrow Go interface with a PowerShell-backed first
  implementation; PowerShell does not leak into the core or the data plane.
- OCI is the portable image envelope; raw disk for VZ and VHDX for Hyper-V.
- Windows 11 Pro's two-guest limit is enforced by a host-wide Paca lease, not
  just Vole's `--jobs`.
- No cross-platform shell emulation. Vole gets explicit shell selection; Paca
  runs argv.
- Clean cutover: Swift is the reference during the port, then deleted. Existing
  macOS images and state are read in place.

The document also lays out M0 spikes, the two-platform architecture, the Windows
image/agent design, acceptance gates, and risks. The README links the plan and
marks the current requirements as applying to the Swift implementation.

The plan recommends closing the open Swift parity changes (#43–#49) as
superseded, retaining their branches and folding their behaviour into the Go
port. The Xcode and signing shell scripts are the reusable pieces.

Refs 01M91ZJAAXB3VHECX9TZVR21G9.
