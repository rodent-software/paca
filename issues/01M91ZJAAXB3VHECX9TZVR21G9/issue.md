---
title: "Tracking: replace Tart with Paca as Vole's macOS backend"
state: open
author: keenan
created: 2026-12-05T02:12:12Z
labels:
  - tracking
  - v2
---
Paca is Vole's macOS job backend. This issue tracks what remains before it is a
replacement for Tart on Vole's path. The original plan here — a Vole macOS job
class plus a Paca backend — is implemented and is recorded below rather than
left as open milestones.

Why Paca exists at all: Tart moved to `openai/tart` under FSL-1.1-ALv2, whose
Permitted Purpose excludes making it available in a commercial product or
service offering substantially similar functionality, and Vole ships a macOS
runner. The replacement is judged on Tart's behaviour on Vole's path, not Tart's
CLI: `docs/tart-parity.md`.

## What works now

- [Vole #429](https://rodent.software/vole/n/429) added `ci/execute/paca` and `vole runner --executor paca`. A macOS
  job names a prepared local Paca image and carries the `macos` label.
- Paca #34 added explicit guest paths (`/workspace`, `/cache`, `/run/vole`).
- Paca #35 and #37 added the manual smoke workflow and a real, unsigned
  `xcodebuild` build. `tahoe-xcode` is 47 GiB and was built by hand on this Mac.
- The runner runs under launchd with `--jobs 2`. Two simultaneous smoke
  dispatches overlapped and both succeeded, which is the measured two-VM cap.
- Images are the Tart OCI media types (`application/vnd.cirruslabs.tart.*`), so
  `ghcr.io/cirruslabs/macos-*` images assemble and Paca-pushed images stay in a
  layout Tart reads. The Xcode images do not have to be rebuilt from an IPSW.

## Remaining

[Vole #434](https://rodent.software/vole/n/434) is the parity contract; this is the Paca side of it.

- [ ] Network-off mode. Every VM gets a NAT device today, so `network: none` is
      not enforced. Start the VM without a network device and make the claim
      true; then advertise `Network` for `network: bridge`.
- [ ] `image:` as a registry reference in `Prepare`; today the image must be
      prepared locally.
- [ ] `image-file:` semantics for a VM job (a recipe that starts from a prepared
      image and snapshots a new one), or refuse it in the schema.
- [ ] Xcode image pipeline: build, push and pull `tahoe-xcode` by digest instead
      of copying it by hand on one host.
- [ ] Keychain and signing identities: inject a temporary keychain, lock it for
      the step, delete it with the VM, and document the policy.
- [ ] Cancellation and cleanup for a VM that is booting or wedged.
- [ ] Memory and CPU limits mapped from the job and advertised as `Limits`.
- [ ] `Executor.Prune`: reclaim VM disk and images by age (a no-op today).
- [ ] Decide services ([Vole #434](https://rodent.software/vole/n/434) workstream 3). An OCI Linux service image cannot
      run inside a macOS guest; the candidate is host containers published into
      the guest.
- [ ] Copy the checkout in and artifacts out with `paca cp` instead of using the
      virtiofs share as the job tree: the share is ~80x slower on small-file
      workloads (`bench/RESULTS.md`, `m0-a-e5`). Keep `--share` opt-in.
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

Related: #6 (macOS OCI runtime v1), #16 (distribution polish), [Vole #434](https://rodent.software/vole/n/434)
(workflow parity across executors), [Vole #423](https://rodent.software/vole/n/423) (VM backends). Design:
`docs/vole-macos.md`, `docs/tart-parity.md`.
