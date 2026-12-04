---
title: "Tracking: efficiency-first scope and milestones (v1)"
state: closed
author: keenan
created: 2026-12-04T17:16:40Z
labels:
  - tracking
---
## Goal

Paca is the most efficient way to run macOS VMs on Apple silicon. Everything else is deferred until that claim is measurable.

This issue is the scope of record for v1: the metrics, the milestone order, and what is deliberately not being built.

## What "efficient" means (falsifiable)

Measured on one named machine (model + macOS build pinned in `bench/`), reported as p50/p95, compared against baselines (`openai/tart`, a minimal raw `VirtualMachine` sample, optionally Anka):

| # | Metric | Definition | Provisional target |
|---|---|---|---|
| E1 | t_ready | `run` → command exit | ≤ 1.0 s p50 restored, ≤ 3 s p95 |
| E2 | MB/VM | host RSS + VM overhead beyond guest RAM, idle | ≤ 300 MB |
| E3 | density | VMs on a 32 GB host at p95 t_ready | 8+ or max the license allows |
| E4 | disk/VM | bytes added per clone; per-image on disk | ≤ 250 MB warmed; base ≤ 25 GB |
| E5 | I/O ratio | vs bare metal: `xcodebuild` clean, `npm ci`, `git status` on ~50k files | ≥ 0.7 small-file, ≥ 0.9 sequential |
| C | jobs/hour/host | composite: ephemeral VM per job, `npm ci && xcodebuild test` | beat tart on the same box |

Targets are provisional until M0 records baselines.

**Kill criterion:** if restore-to-ready cannot get under ~3 s on target hardware, the latency thesis is dead and Paca becomes a CI-density product instead (E5/E3 lead, E1 relaxes to an ~8 s headless boot). Decided with data in M0/M1, not later.

## Milestones

- [ ] **M0 — harness first (1 wk, no product code).** `paca bench` + committed CSV running E1–E5 against baselines only (tart, raw VZ sample). Two viability probes: (a) VZ state save/restore on macOS guests and how stale it is; (b) headless boot with no WindowServer. **Exit:** reproducible baseline table; no claims without it.
- [ ] **M1 — time-to-ready (3 wk).** Installed guest → agent over vsock → `exec`. Then state save/restore plus the restore re-init path (clock, hostname, keychain, sysctl seeds, DNS), and a warm-pool variant (prebooted, claim-on-run). **Exit:** E1 p50 ≤ 1.0 s restored; pool-vs-restore measured as a documented `--warm N` dial.
- [ ] **M2 — instantiation at ~zero cost (2 wk).** `clonefile` from a sealed base, N VMs in parallel, no byte copies; APFS snapshot/delta accounting; prune/GC that actually returns space. Sealed guest profile: indexing, analytics, softwareupdate, spindump off; headless boot target; minimal launchd set. **Exit:** 10 VMs from one base in < 1 s; 50-cycle disk high-water mark flat.
- [ ] **M3 — memory & density (3 wk).** Right-size defaults (2 vCPU/4 GB), verify whether the macOS guest supports ballooning/reclaim, guest swap policy, p95 under contention. Confirm Apple's concurrent-VM license cap and set E3 to it. **Exit:** 8 VMs on 32 GB at p95; E2 ≤ 300 MB; contention curve published.
- [ ] **M4 — I/O parity (3 wk).** virtiofs share topology (one multi-share vs many devices), cache/FUSE options, ro vs rw, vs copy-in and NFS. Benchmark on a real repo with `node_modules` and `DerivedData`. **Exit:** E5 targets met or the gap characterized with a chosen documented default.
- [ ] **M5 — lifecycle efficiency (3 wk).** Long-lived launchd daemon owning VMs so CLI startup is < 50 ms of t_ready; crash-safe state (orphaned VMs, stale clones, locked disks); `kill -9` recovery; 100-cycle soak with flat RSS and disk. **Exit:** soak passes; zero orphans.
- [ ] **M6 — prove the composite (2 wk).** Ephemeral VM per job, N parallel, jobs/hour/host and energy (`powermetrics`) vs tart. **Exit:** the "most efficient" claim, or back to M3/M4.

~17 weeks for 1–2 engineers.

## Out of scope until M6 (then re-decide)

Registries, `build`, Dockerfile/Containerfile semantics, OCI media types and layer formats, multi-host orchestration, GUI apps, Xcode baked into images.

Image source for v1: `paca image create --ipsw` (`VZMacOSInstaller`) into a local content-addressed store, plus a cheap importer for existing tart VMs if it is genuinely cheap. Distribution is not efficiency.

## Facts that gate the scope

1. **Restore staleness** — if re-init costs 1–2 s per restore, the M1 win evaporates. Probe in M0.
2. **License cap** — Apple's macOS SLA has historically capped concurrent macOS VMs per host; if it binds, density tops out and CI scale is out of scope.
3. **virtiofs small-file starvation** — if `node_modules`/`DerivedData` workloads collapse, "edit on host, build in VM" becomes copy-in and the UX plus benchmark change.
