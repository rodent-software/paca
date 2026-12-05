---
title: "R3: copy-in/copy-out over the agent and stdin streaming"
state: merged
author: keenan
base: main
head: 850c74eb80d5b5dadbd227e05c02da7470209ecf
head_ref: oci/r3-copy-io
created: 2026-12-05T00:17:10Z
merged_base: 05113c04b8fc5c965975c3ac827c3e34dd8eae89
merged_head: 850c74eb80d5b5dadbd227e05c02da7470209ecf
merged_by: keenan
merged_at: 2026-12-05T00:24:45Z
---
R3, first half: a run can copy a working tree in, build it, and stream results
out — all over the agent, with no guest networking involved.

- **Stdin streaming**: new `.stdin`/`.stdinEnd` frames and `ExecRequest.stdin`.
  The agent feeds the child's stdin from frames in the same loop that handles
  signals/EOF; the vmhost forwards stdin frames from the control socket.
- **`paca cp <src> <dst>`**: exactly one side is `<run>:<path>`. Directory
  contents copy into the destination; files copy byte-for-byte. Copy-in tars (or
  cats) over stdin; copy-out streams guest tar into a host extractor. It reuses
  the existing one-request-per-connection control protocol by combining
  "mkdir + tar" into a single exec.
- **`paca ip <run>`** asks the guest for `ipconfig getifaddr en0` over the
  agent (no lease-file guessing).
- Stable seed-derived MAC addresses for preparation and runs, instead of a new
  random address per boot (the host lease table had 135 entries).

Evidence on tahoe-base:
- 22 MB tree (`main.c`, `src/a.txt`, 20 MB random file) copied in in 0.15 s.
- `clang -O2 -o hello main.c` in the guest, `./hello` printed "hello from
  guest" via `paca exec --cwd`.
- sha256 of the 20 MB file matched in guest and host; copied out in 0.13 s.
- File copy-in exact path, directory copy-out and file copy-out all verified.
- `swift test` passes (stdin frame/exec-flag tests added).

Deliberately not in this change:
- **Live directory shares and host-to-guest port publishing.** Both need guest
  networking, which only comes up on some cold boots (the guest often has no
  DHCP lease; `ipconfig getifaddr` is empty until a renew). I prototyped both: a
  VZ virtiofs share and a host-side proxy to the guest IP, and neither is
  trustworthy until the guest network is deterministic. The honest next step is
  a static/agent-configured network (the agent runs as root and can set en0)
  rather than another retry loop.
- Guest background processes are still reaped when the exec connection closes
  (needed for `paca exec -- python3 -m http.server` style services). Root cause
  not yet found; foreground work (builds, tests) is unaffected.
- Image preparation still uses the SSH stopgap and inherits the DHCP flake; it
  retries but can fail twice in a row.

Next within R3: deterministic guest networking (static IP via agent), then
publish/shares on top of it. R4 (the OCI contract decision) is unaffected.
