---
title: "Windows: HCS runtime and Pacafile builder"
state: closed
author: keenan
created: 2026-12-07T00:59:33Z
labels:
  - hcs
  - v2
  - windows
---
Split from #63. The Pacafile and Paca-native artifact contract is now in place
for Linux rootfs and macOS disk images; Windows is the remaining guest family.

Related: #52 (Hyper-V HvSocket spike), #25 (macOS/Vole image backend).

## Goal

Run a Windows guest end to end on a Windows host through Hyper-V/HCS, then
support Windows Pacafile builds that produce a bootable Paca VHDX artifact.

This is the S3 milestone in `docs/scope.md`: one Windows VM per workload with
the same load/boot/exec/destroy model as the Linux and macOS paths. Windows
guests on KVM/VZ remain S4 and are not part of this issue.

## Current state

- `cmd/paca/runtime_windows.go` is a stub: `run`, `create`, `image commit` and
  `image prepare` return "not implemented on Windows yet".
- `internal/agent/listen_windows.go` has no HvSocket transport yet.
- `cmd/paca/build_other.go` returns "Pacafile build is not implemented on this
  host yet" for Windows.
- `paca image import --disk file.vhdx --os windows` already represents a VHDX
  base as Paca chunks; the runtime and builder do not consume it yet.
- `docs/spikes/hyperv.md` contains the HCS spike notes.
- #52 is the prerequisite spike for HvSocket.

## Work

### 1. HvSocket agent transport

Consume the result of #52:

- implement the Windows guest listener in `internal/agent/listen_windows.go`
- connect the host side to the agent protocol
- preserve the existing exec/stdin/stdout/stderr/exit-status contract
- test connection failure, timeout and cancellation paths

### 2. HCS lifecycle

Implement the Windows runtime behind the shared `internal/runtime` surface:

- `create`, `start`/`run`, `exec`, `cp`, `stop`, `rm`, `ps`, `gc`
- boot from a VHDX image; keep image state separate from the per-run disk
- copy-in/copy-out over the agent, not host paths
- forward cancellation and termination
- leave no VM, HCS compute system, run directory or temp image after success,
  failure, timeout, cancellation or a killed runner
- make unsupported operations return clear errors

Networking and `--publish` can follow once the lifecycle works.

### 3. Windows base image path

Decide and document how a Windows base VHDX is created and licensed:

- local VHDX import only, or
- a documented base-image creation path.

`paca image import` already writes Paca VHDX chunks; finish the load/run path and
document the required prepared-image state.

### 4. Pacafile Windows builder

Implement the Windows disk builder:

- `platform.os: windows`, `boot: disk`, VHDX output
- `run`, `copy`, env/cwd/user and secrets
- `reboot` if the lifecycle can support it safely
- declared cache mounts
- commit disk/agent state, save a Paca artifact, write `Pacafile.lock` with
  base/output/builder/context digests
- digest-pinned bases and the same `--allow-floating` policy as other guests
- boot the output and run a command before calling the milestone done

Step-level caching can be a follow-up if the VHDX snapshot model needs its own
design; do not block the first end-to-end builder on it.

### 5. Tests and documentation

- Test on a Windows 11 host with Hyper-V enabled.
- Cover success, failed step, timeout, cancellation, stale/orphan cleanup.
- Add a Windows Pacafile example once the builder works.
- Update `docs/scope.md`, `docs/pacafile.md`, README and the HCS runbook.
- Do not reintroduce OCI, Docker/Podman or Tart.

## Acceptance

- A Windows guest boots through `paca run`/`create` and executes through the
  agent.
- A Windows Pacafile builds a Paca VHDX artifact, and the pulled output boots
  and executes.
- No stray VM or temporary state remains after success, failure, timeout,
  cancellation or a killed runner.
- Unsupported steps and hosts fail before boot with clear errors.
- The image path uses Paca media types only.

## Open questions

- Is VHDX import sufficient for the first Windows base, or is a documented
  base-creation path required?
- Which HCS networking model should be used for `--publish` and NAT?
- Is `reboot` support needed for the first builder milestone?
- What Windows/Hyper-V version is the support floor?

## Non-goals

- Windows guests on Linux KVM or macOS VZ (S4).
- GUI guests or nested virtualization.
- The Vole-backed artifact store.
- Remote image push.
