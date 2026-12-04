---
title: "M0: bench harness and committed baseline table"
state: closed
author: keenan
created: 2026-12-04T17:21:43Z
labels:
  - harness
  - m0
assignees:
  - keenan
---
Part of #1 (M0). No product code: bench tooling only.

## Deliverable

`paca bench` — a Swift CLI that runs the E1–E5 measurements defined in #1
against baselines only (tart, raw `Virtualization.framework`), and appends
results to a committed CSV (`bench/runs/<date>-<machine>.csv`).

## Requirements

- Pin the machine in every row: model identifier, chip, RAM, macOS build,
  tools (tart version), git revision of the harness.
- Every metric reported as p50/p95 over N≥20 samples, with the sample count and
  run conditions recorded.
- Warmup runs excluded and labelled as such.
- Same workload definitions across drivers so tart and raw VZ rows are
  comparable (E1 `run` → command exit; E2 host RSS overhead; E3 VMs at
  p95 on 32 GB; E4 clonefile/APFS bytes added; E5 `git status` on ~50k files,
  `npm ci`, `xcodebuild` clean vs bare metal).
- Deterministic exit: a run either completes all samples or exits non-zero with
  the partial CSV preserved.

## Exit

Reproducible baseline table committed: two independent runs of the same harness
on the pinned machine agree within a stated spread, and every #1 target has a
measured baseline (or an explicit "not measurable yet, reason").

## Notes

- Host: MacBookPro18,3 / M1 Pro 10-core / 32 GB / macOS 26.6.2 (25G83).
- Guest: `ghcr.io/cirruslabs/macos-tahoe-base:latest` (tart image, macOS 26).
