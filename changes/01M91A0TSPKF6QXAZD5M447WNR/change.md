---
title: "R0: paca run — boot an image and propagate the command's exit status"
state: merged
author: keenan
base: main
head: c857aa33e5ab56d18e9d2d3b38117aed0c06d572
head_ref: oci/r0-run
created: 2026-12-04T19:55:39Z
merged_base: beae4ea31a7a5f84636413d5a466075098c59133
merged_head: c857aa33e5ab56d18e9d2d3b38117aed0c06d572
merged_by: keenan
merged_at: 2026-12-04T20:51:39Z
---
`paca run` works end to end, with no tart process in a run.

What it does:
- clones the assembled image with clonefile into `~/.paca/runs/<id>`, gives the
  clone a fresh locally-administered MAC, boots it with Virtualization.framework
  (macOS and Linux guest configurations), waits for the DHCP lease + SSH, runs
  the command, propagates its exit status, stops and deletes the run.
- `paca run <image> [--] <cmd...>`, with `--user`, `--password`, `--timeout`,
  `--memory`, `--cpu`, `--home`, `--keep`.
- PacaRuntime owns config decoding, VZ lifecycle, guest address discovery and
  exec. The bench process runner moved to PacaSupport so both targets share it.

Validated on this host (MacBookPro18,1, macOS 26.6.2):
- `paca run ubuntu-24.04 -- uname -a` → correct output, 6.1–7.3 s across three
  runs; `sh -c 'exit 42'` → process exit 42.
- `paca run tahoe-base -- sw_vers -productVersion` → 26.6.2 in 10.3 s;
  `sh -c 'exit 7'` → exit 7. (tahoe-base was copied from the local tart image
  for this test; pulling the 27 GB macOS image is not part of this CR.)
- No run directories left behind; images untouched.

Caveats, stated rather than hidden:
- Exec is over SSH with the image's default account (user/password options,
  printed note). This is the R0 stopgap; R1 replaces it with Paca's own agent
  over vsock, at which point the password path goes away.
- Output is buffered until the command exits (no streaming yet), no tty, no
  signal forwarding, and a killed CLI can leave a run directory behind.
- One first run immediately after a pull failed to get a DHCP lease and never
  reproduced; the failure path now includes VM state and the serial tail.
- The 2-concurrent-macOS-VM cap still applies; `run` does not queue.

Next: R1 guest agent (vsock, launchd, image preparation), then R2 lifecycle
(exec into a running VM, streaming stdio, signals, orphan GC).
