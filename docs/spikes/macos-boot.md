# macOS VZ cold boot spike

Question: macOS/VZ cold boot to the guest agent is ~7–9 s. Where does that time
go, and can the product reduce it without changing the guest contract?

Host: `MacBookPro18,1`, Apple M1 Pro (10 cores), 32 GiB, macOS 26.6.2 (25G83).
Guest base: the existing `tahoe-base` prepared image, macOS 26.6.2, 4 CPUs and
8 GiB unless noted. The measured number is wall time for `paca create` to return
(the daemon has written `agent.ready`), with `paca stop`/`paca rm` between
samples. Guest clocks can be up to ~0.5 s behind the host during early boot, so
phase timings below use the host clock unless they are explicitly guest launchd
log timestamps.

## Finding: the agent waited for ServiceManagement, not for VZ

The VM itself starts quickly:

- `paca create` clone + daemon startup: ~10 ms.
- `VZVirtualMachine` create/validate: ~10–15 ms.
- `VZVirtualMachine start` completion: ~160 ms.
- macOS kernel boot to launchd: ~2.3–2.5 s.
- launchd bootstrapper to first system daemon spawn: ~1.1 s.

The old agent plist lived in `/Library/LaunchDaemons/dev.paca.agent.plist`.
launchd does not start third-party legacy daemons there until its
ServiceManagement auxiliary bootstrapper (`com.apple.xpc.smd`) finishes. On
this host that happens ~6.2 s after kernel boot, ~4.5 s after launchd starts:
`smd` has to query `backgroundtaskmanagementd`, register the legacy plists and
mark bootstrapping complete. The agent was therefore spawned only just before
ready, and host `Connect` attempts before that got an immediate connection
reset rather than a stall.

launchd's built-in system launch-daemon path list includes
`/Library/Apple/System/Library/LaunchDaemons` (a writable path on the Data
volume, already used by XProtect/USB daemons). A plist there is started with
the system daemons: in a cold-boot trace `dev.paca.agent` was spawned 1.2 s
after launchd bootstrapper start, alongside the first system daemons, and 2.5 s
before auxiliary bootstrapping completed. This removes the `smd` delay without
touching the sealed system volume.

Two other costs were on the critical path:

- `/workspace` was a 4 GiB HFS RAM disk created with `hdiutil`/`newfs_hfs`.
  That costs ~0.25 s when the guest is idle and 0.8–1.8 s when the agent starts
  while launchd is still busy, because `hdiutil` waits for its helper daemon.
  macOS has `/sbin/mount_tmpfs`; mounting a 4 GiB tmpfs takes ~5 ms.
- The default NAT network configuration script required two consecutive
  matching `ifconfig` checks with `sleep 1` between them, so it paid at least
  ~1 s and ~2.2 s when the early agent started before `en0` appeared.

## Product changes

Runtime only (existing images benefit immediately):

- `internal/hypervisor/vz/bridge.h`: attach the disk with
  `VZDiskImageCachingModeCached` and `VZDiskImageSynchronizationModeFsync`
  instead of the automatic cache default.
- `internal/runtime/runtime_darwin.go`: create `/workspace` with
  `/sbin/mount_tmpfs -s 4g /workspace` instead of an HFS RAM disk via
  `hdiutil`; poll the NAT interface every 0.1 s instead of sleeping 1 s between
  the two confirming checks.

Image preparation (new/re-prepared images):

- `internal/runtime/prepare_darwin.go`: install
  `dev.paca.agent.plist` under
  `/Library/Apple/System/Library/LaunchDaemons/` and remove the old plist from
  `/Library/LaunchDaemons/`. Existing prepared images keep working; run
  `paca image prepare <image> --force` to move the plist and get the early
  start. A reprepare on `tahoe-base` took 21.6 s.

## Measurements

Same host and host session, `CPU 4` (the image default), wall time of
`paca create` to ready:

| Binary / image | Network | n | Samples (s) | p50 | Mean |
|---|---|---:|---|---:|---:|
| Old binary, existing `tahoe-base` | none | 3 | 7.66, 7.68, 8.14 | 7.68 s | 7.83 s |
| Old binary, existing `tahoe-base` | nat | 3 | 9.15, 9.17, 9.18 | 9.17 s | 9.17 s |
| New binary, existing `tahoe-base` (runtime only) | none | 3 | 7.16, 7.16, 7.16 | 7.16 s | 7.16 s |
| New binary, existing `tahoe-base` (runtime only) | nat | 3 | 7.40, 7.41, 7.89 | 7.41 s | 7.57 s |
| New binary, re-prepared `tahoe-base` | none | 5 | 4.40, 4.64, 4.64, 4.65, 4.65 | 4.64 s | 4.60 s |
| New binary, re-prepared `tahoe-base` | nat | 5 | 5.66, 5.90, 5.90, 5.90, 5.90 | 5.90 s | 5.85 s |

Against the old binary on the existing image, the re-prepared image is ~40%
faster with `network none` and ~36% faster with NAT. Runtime changes alone
save ~0.7 s with `none` and ~1.8 s with NAT on an unreprepared image.

With the early agent path, CPU 4 and CPU 8 were equivalent: re-prepared image
with `network none` and CPU 8 measured 4.44/4.48 s (n=2), versus 4.40/4.64 s at
CPU 4. No default CPU change is needed.

### Where the old time went

Representative old-binary `network none` boot on CPU 4:

| Phase | Time |
|---|---:|
| CLI clone, state, daemon spawn | ~10 ms |
| VZ machine create + `start` return | ~0.16 s |
| Kernel boot → launchd | ~2.3–2.5 s |
| launchd → first system daemon spawn | ~1.1 s |
| launchd → `smd` auxiliary bootstrap completes / legacy agent spawn | ~6.2 s after kernel boot |
| Host wait for agent (`waitForAgent`) | ~6.9–7.5 s |
| Old `/workspace` HFS RAM disk | ~0.29 s late / 0.8–1.8 s early |
| `waitReady` 250 ms polling residual | ~0.1–0.25 s |

Early-boot `paca-agent` host connect attempts returned
`Connection reset by peer` in 0–25 ms; there was no HvSocket-style pending-dial
stall. The delay was entirely guest boot/launchd work.

### Experiments

CPU/memory sweep on the existing image with the old runtime (wall time to
ready, 2 samples each):

| CPUs / memory | Samples |
|---|---|
| 2 / 4096 MiB | 9.67, 10.16 s |
| 4 / 4096 MiB | 8.15, 7.66 s |
| 4 / 8192 MiB | 7.66, 7.66 s |
| 6 / 8192 MiB | 6.90, 6.91 s |
| 8 / 4096 MiB | 6.64, 6.65 s |
| 8 / 8192 MiB | 6.65, 6.89 s |
| 10 / 8192 MiB | 6.89, 6.89 s |
| 12 CPUs | rejected: exceeds the host's 10 CPUs |

More CPUs speed the old path because launchd/system work finishes sooner before
`smd` spawns the agent. Memory had no measurable effect. Once the agent uses
the early path, 4 CPUs are already as fast as 8.

Workspace: old `hdiutil` HFS path took 0.198 s + 0.028 s + 0.020 s for
attach/newfs/mount warm, and up to ~1.8 s during early boot; tmpfs mount took
0.005 s. tmpfs supports xattrs, `paca cp` in/out, and the `/workspace` write
test passed.

Disk cache modes on the fast image, CPU 4, `network none`:

| Mode | Samples |
|---|---|
| Automatic | 5.47, 4.89 s |
| Cached + Fsync | 4.392, 4.390 s |
| Uncached | 4.895, 4.896 s |
| Cached + unsynchronized (unsafe) | 4.395, 4.390 s |

Cached+Fsync saves ~0.5 s; disabling synchronization gave no extra win and was
not used.

Lean image profile experiment: copying a plist plus disabling ~189 stock
services in `/var/db/com.apple.xpc.launchd/disabled.plist` reached 4.39 s
(`none`, n=2) and 5.39 s (`nat`, n=2). Disabling WindowServer alone did not
help (4.90 s `none`, 6.15–6.40 s `nat`). The broad service disable was not
adopted: it changes guest capabilities (GUI/audio/wireless/update/etc.) and
needs image-specific compatibility testing. Removing the stale
`/Library/LaunchDaemons/org.cirruslabs.tart-guest-daemon.plist` from a
tart-derived image is still worthwhile hygiene; it currently spawns, exits 1,
and retries during boot.

## Verification and cleanup

- Re-prepared `tahoe-base` with the new binary: `create`, `exec`, `cp` in/out,
  `/workspace` tmpfs write + xattr test, NAT `en0` address/default route/resolv
  check, and stop/rm all passed.
- `paca image prepare --force` moved the plist, removed the legacy plist in the
  resulting image, and the new image booted through the early path.
- `go test ./internal/runtime ./internal/hypervisor/vz` and `go vet ./...`
  passed.
- All test runs were stopped/removed; the isolated test home was under `/tmp`.

## Caveats

- `/Library/Apple/System/Library/LaunchDaemons` is a launchd-scanned path used
  by Apple's system daemons on this macOS build. It is writable on the Data
  volume and worked on macOS 26.6.2; a future macOS could change its scan list,
  so the fallback legacy location should stay documented.
- Existing images need `paca image prepare <image> --force` to get the early
  agent path. Runtime-only changes (tmpfs, network polling, cached disk) work
  on images as-is.
- `VZDiskImageCachingModeCached` trades host memory for disk cache; it did not
  change guest semantics, but host memory pressure under many concurrent VMs
  was not measured (the macOS licence cap is still 2 guests per host).
- Warm pools and snapshot restore remain much faster than any cold boot
  (warm claim + first exec p95 185–273 ms); this work narrows cold boot, not
  the pre-booted path.
