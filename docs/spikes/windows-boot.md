# Windows HCS cold boot spike

Question: why does a prepared Windows 11 guest take ~30 s from HCS start to
the first agent command, and can the product reduce that cold-boot time?

Host: `rodent-2`, Windows 11 Pro 10.0.26300, 20 logical CPUs, 32 GiB RAM,
Hyper-V enabled, Medium-IL `Hyper-V Administrators` token. Guest base:
`C:\paca-spike\base.vhdx` (prepared Windows 11 Enterprise Evaluation 26100
x64 with `paca-agent.exe` installed as automatic service `paca-agent`),
imported as `win-base` with the defaults 2 CPUs and 2048 MiB. The measured
number is `paca run --timing` from HCS start to the first agent command.

## Finding: Windows boots in ~5 s; the other ~25 s was an early HvSocket dial stall

The old product binary measured 30.6 s cold boot, matching the M0-B spike's
p50 30.45 s to a guest ping. The time was not Windows booting:

- HCS create/start itself is ~0.15–0.2 s.
- Windows records `The operating system started` at 16:26:41.5.
- A temporary debug build of `paca-agent.exe` logged service initialization
  and `ListenHvsock` completion at 16:26:47.6 (+20 ms after process start).
- The host's `run.json` was written at 16:26:40.6, and `agent.ready` was not
  written until 16:27:11.2: **22.6 s after the guest agent was already
  listening**.

The guest was reachable in about 7 s from run-directory creation; the host
spent the remaining time inside the first HvSocket connect. `go-winio`'s
HvSocket `Dial` uses an overlapped `ConnectEx`, and its `asyncIO` path does not
cancel the pending operation when the Go context expires. A connect issued
before the guest's listener exists does not complete when the listener binds
later; it stays pending until the Windows HvSocket connect timeout (~30 s from
the attempt). Dialing from a fresh socket after the listener is ready succeeds
immediately.

Two controls confirmed this:

1. Adding a temporary 7 s sleep before the first dial in `create` made
   `create` ready in ~7.4 s instead of ~31 s.
2. Launching overlapping dial attempts and using the first success made
   `paca run` boot in 4.5–5.2 s, and snapshot restore connect on the first
   attempt.

A fixed sleep was not used in the product: it penalizes immediate snapshot
restores and slower-booting images.

## Product fix

`internal/hvsocket/hvsocket_windows.go` now implements `Dial` as overlapping
`winio.Dial` attempts every 250 ms, bounded to 64 in-flight attempts, and
returns the first successful connection. The per-dial context is cancelled
when one wins; losing attempts close their sockets when the kernel connect
returns. `internal/hypervisor/hcs/machine.go` uses that dialer for Windows
guests with the caller's overall boot deadline. Linux HCS guests keep their
existing serial-marker wait and AF_VSOCK path.

No guest image, service, or HCS configuration change was required.

## Measurements

### Cold boot: old vs fixed binary (alternating samples)

| Sample | Old binary boot | Fixed binary boot | Fixed first exec |
|---|---|---|---|
| 1 | 30624 ms | 4547 ms | 1169 ms |
| 2 | 30613 ms | 5153 ms | 895 ms |
| 3 | 30563 ms | 4942 ms | 975 ms |

Boot fell from ~30.6 s to 4.5–5.2 s (~82–85% lower). The first exec is
0.9–1.2 s because Windows is still finishing background startup at ~5 s;
subsequent execs on the same guest measured 180–200 ms. A separate
`paca run` set measured boot 4667–4911 ms (5 samples).

`paca create` ready time measured 4969, 6504 and 6520 ms including the CLI and
wait; `agent.ready` itself appeared ~4.8 s after run-directory creation.

### Downstream improvements on the same host/image

| Flow | Before fix | After fix |
|---|---|---|
| `paca run` cold boot | 30.6–31.3 s | 4.5–5.2 s |
| `paca snapshot create` | 34.3–36.2 s (agent ready 30.6 s, save 2.8–2.9 s) | ~8.5–8.6 s (agent ready 4.6–4.8 s, save 1.9 s) |
| `paca run --snapshot` restore boot | p50 2.61 s (n=5) | p50 1.68 s; samples 1605, 1657, 1676, 1692, 1735 ms |
| Restore first exec | 22–25 ms | 22–23 ms |
| `paca snapshot create` state/disk size | state ~535 MiB, disk ~4.5 GiB | state ~295 MiB, disk ~3.7 GiB (less dirty memory/disk after the shorter boot) |
| Warm pool fill | 32.4 s | 5.2–5.3 s (two samples) |
| Warm pool claim | ~125 ms measured | ~125 ms (unchanged path) |
| `paca run --network nat` | 38.6 s | 13.8 s (NAT guest configuration still adds ~8–9 s) |
| `paca run --share` | 36.7 s | 13.0 s (share helper PowerShell adds ~8 s when run early) |
| `paca run --vtpm` | 31.2 s | 6.2 s |

Snapshot restore boot is now below the 2 s scope target in five samples on
`rodent-2` (max 1735 ms); the warm pool remains the ~0.4–0.5 s fast path and
snapshot restore remains opt-in. The saved state is smaller because the guest
has written less memory and disk state by the 5 s boot point.

### Resources tried

Once the dial stall was removed, CPU and memory sweeps gave no clear default
change; later samples were also affected by host load. Measured boot times
(2 samples each unless noted):

| CPUs / memory | Boot samples |
|---|---|
| 1 / 2048 MiB | 6789, 7696 ms |
| 2 / 2048 MiB (default, earlier 5-sample set) | 4667, 4745, 4784, 4829, 4911 ms |
| 2 / 2048 MiB (later set, n=3) | 6008, 6165, 6379 ms |
| 4 / 2048 MiB (later set, n=3) | 5701, 5712, 5786 ms |
| 2 / 4096 MiB | 6102, 6455 ms |
| 4 / 4096 MiB | 5684, 5882 ms |
| 8 / 4096 MiB | 5600, 5681 ms |

One CPU clearly slows boot. Four or more CPUs were ~0.3–0.4 s faster than two
in the later sequence, but that is small relative to host variance and would
raise default VM CPU usage; no default was changed. No image surgery
(disabling services/tasks or Defender) was attempted because it would make the
prepared image less general and the remaining ~4–5 s is normal Windows boot
work.

## Verification and cleanup

- `paca run` (five samples), `paca create`/`exec`, `paca snapshot create`/five
  restores, `--network nat`, `--share`, `--vtpm`, and warm-pool
  fill/claim/drain all ran with the fixed binary on `rodent-2`.
- Each flow ended with `existingSystems: 0` from the HCS probe; no run
  directories or snapshots were left behind, and test homes/files were
  removed.
- Gates: `go test ./...`, `go vet ./...`, Linux cross-build, and Windows build
  pass.
