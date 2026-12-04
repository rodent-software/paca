# Paca

The most efficient way to run macOS VMs on Apple silicon.

**Status: pre-alpha.** No runnable code yet. Scope, targets and milestones are
tracked in [#1](https://rodent.software/paca/issues/01M910XQTMDEKHDVZ8SBY6J811).

## Why

macOS has no namespaces or cgroups, so an isolated macOS environment is a
virtual machine, not a process. That makes the interesting engineering problem
VM efficiency rather than container plumbing: how fast a machine can be ready,
how little memory and disk it costs, and how close I/O gets to the host.

Paca is scoped around those numbers and nothing else. Efficiency is defined as
five measured quantities on a pinned machine, reported p50/p95 and compared
against baselines (`openai/tart`, a minimal raw `VirtualMachine` sample):

| | Metric | Provisional target |
|---|---|---|
| E1 | time-to-ready, `run` → command exit | ≤ 1.0 s p50 restored |
| E2 | host overhead per VM | ≤ 300 MB |
| E3 | VMs on a 32 GB host at p95 | 8+ or the license cap |
| E4 | disk added per clone | ≤ 250 MB warmed |
| E5 | I/O vs bare metal (`xcodebuild`, `npm ci`, `git status`) | ≥ 0.7 small-file |

Targets are provisional until baselines are recorded, and every milestone below
exits on a number from the benchmark harness rather than on an opinion.

## Roadmap

| | Milestone | Exit criterion |
|---|---|---|
| M0 | Benchmark harness and baselines | Reproducible baseline table |
| M1 | Time-to-ready: state restore + warm pool | E1 p50 ≤ 1.0 s |
| M2 | Instantiation via `clonefile`, sealed guest profile | 10 VMs from one base in < 1 s |
| M3 | Memory and density | 8 VMs on 32 GB, E2 ≤ 300 MB |
| M4 | I/O parity on real workloads | E5 targets met or characterized |
| M5 | Daemon, crash safety, soak | 100 cycles, flat RSS and disk |
| M6 | Prove the composite (jobs/hour/host) | Beat the baseline |

If restore-to-ready cannot get under ~3 s, the latency thesis is dead and the
project becomes a density play instead. That is decided with data in M0/M1.

## Requirements

- Apple silicon. Intel Macs are not supported.
- Host macOS 26 as the primary target, tracking the newest
  `Virtualization.framework` capabilities. The floor is confirmed by the M0
  probes, not assumed.

## Non-goals (for now)

Registries, `build`, Dockerfile semantics, OCI media types and layer formats,
multi-host orchestration, GUI apps, and Xcode baked into images. Images come
from `paca image create --ipsw` into a local content-addressed store.

Distribution is not efficiency. Those features get reconsidered after M6.
