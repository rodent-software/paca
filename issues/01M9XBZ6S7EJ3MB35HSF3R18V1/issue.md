---
title: "Windows Pacafile builder: step-level build cache"
state: closed
author: keenan
created: 2026-12-15T17:28:27Z
labels:
  - cache
  - hcs
  - v2
  - windows
---
Follow-up from #70. The Windows Pacafile builder runs steps, materializes declared cache directories in/out through the agent, and sends/pushes the resulting VHDX artifact. However `cache: true` on a step is not implemented on Windows: the builder logs "step caching is not implemented on Windows yet; running step" and executes every time, even when caching is enabled.

## Work
- Implement per-step build caching for Windows using the same Pacafile cache semantics and key inputs as Linux/macOS (base state, prior step snapshot/state, step definition/context), with `--no-cache` bypass and cache-hit skipping.
- Determine the state mechanism: VHDX differencing/checkpoint/restore or a snapshot/restore path once available; keep the sealed base untouched and clean temporary build state on success and failure.
- Preserve existing secret/cache directory behavior and `Pacafile.lock` provenance; handle cache invalidation and corrupt/missing cache entries safely.
- Add builder tests for hit/miss, invalidation, `--no-cache`, and killed-run cleanup; update `docs/windows.md` and `docs/pacafile.md`.

## Acceptance
- A second build of an unchanged cacheable step skips execution and produces an equivalent bootable Paca VHDX artifact; changing context, step, or base misses and rebuilds.
- No leftover VHDX chains, temp dirs, HCS systems, or cache entries after failed/killed builds.
