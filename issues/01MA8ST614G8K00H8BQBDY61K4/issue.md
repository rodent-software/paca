---
title: "Pacafile UX: add step progress, cache visibility, timing, and failure debugging"
state: closed
author: keenan
created: 2026-12-20T04:02:01Z
---
Pacafile build progress is hard to follow:

- Step numbers in logs and errors are 0-based.
- There are no step headers, so output from multiple steps runs together.
- Cache hits print an internal digest, cache misses are silent, and disabled-cache messages are inconsistent.
- Failed builds report only the exit status after the raw output and remove the builder VM with no debugging path.
- Linux builds do not install the interrupt cleanup used by macOS/Windows.

Acceptance criteria:
- Steps are reported 1-based with a header before step output (`[1/N] run: ...` / copy / reboot) and elapsed timing.
- Cache hit, miss, save, and disabled messages clearly identify the step and reason; final output summarizes step count and cache results.
- Failures identify the step and command/action and support `--keep` (or equivalent) to retain the failed builder for inspection.
- Linux builds handle interrupt/termination cleanup consistently.
