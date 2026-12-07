---
title: "Tracking: replace Tart with Paca as Vole's macOS backend"
state: closed
author: keenan
created: 2026-12-05T02:12:12Z
labels:
  - macos
  - vole
---
# Tracking: replace Tart with Paca as Vole's macOS backend

Paca is Vole's macOS job backend. This issue tracks the remaining parity work
before it fully replaces Tart on Vole's path. The original Vole executor and
runner integration is implemented and is recorded below rather than left as
open milestones.

Why Paca exists: Tart moved to `openai/tart` under FSL-1.1-ALv2, whose Permitted
Purpose excludes making it available in a commercial product or service offering
substantially similar functionality, and Vole ships a macOS runner. The
replacement is judged on Tart's behaviour on Vole's path, not Tart's CLI:
`docs/tart-parity.md`.

## Current state

- [Vole #429](https://rodent.software/vole/n/429) added `ci/execute/paca` and
  `vole runner --executor paca`. A macOS job names a prepared local Paca image
  and carries the `macos` label.
- Paca #34 added explicit guest paths (`/workspace`, `/cache`, `/run/vole`).
- Paca #35 and #37 added the manual smoke workflow and a real, unsigned
  `xcodebuild` build.
- The runner runs under launchd with `--jobs 2`. Two simultaneous smoke
  dispatches overlapped and both succeeded, which is the measured two-VM cap.
- Images are now Paca artifacts, not Tart OCI media types. Paca no longer reads
  or writes OCI/Tart manifests; see #63 and `docs/artifacts.md`.
- The macOS disk builder, APFS step cache and end-to-end Pacafile validation are
  complete (#63, #68).
- Remote Paca distribution is tracked separately in #71.

## Remaining

[Vole #434](https://rodent.software/vole/n/434) is the parity contract; this is
the Paca side of it.

- [ ] Network-off mode. Every VM gets a NAT device today, so `network: none` is
      not enforced. Start the VM without a network device and make the claim
      true; then advertise `Network` for `network: bridge`.
- [ ] Resolve `image:` from the Paca artifact store in `Prepare`; today the
      image must be prepared locally. Depends on #71.
- [ ] `image-file:` semantics for a VM job (a recipe that starts from a prepared
      image and snapshots a new one), or refuse it in the schema.
- [ ] Xcode image pipeline: build, publish and pull `tahoe-xcode` by digest
      instead of copying it by hand on one host. Depends on #71.
- [ ] Keychain and signing identities: inject a temporary keychain, lock it for
      the step, delete it with the VM, and document the policy.
- [ ] Cancellation and cleanup for a VM that is booting or wedged.
- [ ] Memory and CPU limits mapped from the job and advertised as `Limits`.
- [ ] `Executor.Prune`: reclaim VM disk and images by age (a no-op today).
- [ ] Decide services ([Vole #434](https://rodent.software/vole/n/434) workstream
      3). An OCI Linux service image cannot run inside a macOS guest; the
      candidate is host containers published into the guest.
- [ ] Copy the checkout in and artifacts out with `paca cp` instead of using the
      virtiofs share as the job tree: the share is ~80x slower on small-file
      workloads (`bench/RESULTS.md`, `m0-a-e5`). Keep `--share` opt-in.
- [ ] Warm pool on top of APFS disk/NVRAM restore, targeting p95 ≤ 1 s to the
      interactive path.
- [ ] Measure Paca against Tart properly: same harness, same image, time to
      first step at one and two VMs, jobs/hour/host, pull time, copy-in
      throughput. There is no head-to-head run yet.

Close when the parity table is met and a signed, notarized build has run under a
Paca-backed runner.

## Non-goals

- Running Linux jobs on Paca. Use Podman/Docker or Apple `container`.
- Running macOS jobs inside a Linux container, or on the runner host.
- GUI apps, nested virtualization, or a long-lived container daemon.
- runc/OCI runtime-spec parity. Vole's seam is `ci/execute.Executor`, so the
  runtime-spec verbs stay a compatibility extra and are not extended for Vole.
- `tart` CLI compatibility.
- OCI or Tart image media types.

## Related

- #41 (licence; required before Paca can be a Vole dependency)
- #63 (Paca-native artifacts, closed)
- #70 (Windows/HCS runtime)
- #71 (Vole-backed artifact store and remote distribution)
- [Vole #434](https://rodent.software/vole/n/434) (workflow parity)
- [Vole #423](https://rodent.software/vole/n/423) (VM backends)
- Design: `docs/vole-macos.md`, `docs/tart-parity.md`
