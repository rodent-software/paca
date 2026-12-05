---
title: "M0: prove the Go/VZ path"
state: merged
author: keenan
base: main
head: 15827947653963ac49bd07fa834aaa9eeada0e7c
head_ref: spike/m0-vz
created: 2026-12-05T19:34:04Z
merged_base: 895e58c8cfe99f0b8e48b479033a075af1cc31b6
merged_head: 15827947653963ac49bd07fa834aaa9eeada0e7c
merged_by: keenan
merged_at: 2026-12-05T19:39:02Z
---
M0-A: prove that the macOS backend can move to Go/VZ.

`spike/vz` builds a VZ configuration from an existing prepared `tahoe-base`
image, boots a clone, connects to the existing agent over virtio-vsock, runs a
command, and optionally mounts a host directory over virtiofs.
`Scripts/spike-vz.sh` builds and signs it with the virtualization entitlement.

Results on this Mac:

- `tahoe-base` boots in ~6.5–6.8 s to the agent under Code-Hex/vz v3.8.0.
- `network: none` has no `en0`.
- `network: nat` has `en0` with the configured MAC.
- A virtiofs share mounts and its marker file is readable.
- The existing protocol-v1 agent handshake works unchanged.

`docs/spikes/vz.md` records the commands and output. This is evidence that the
Swift VZ host can be replaced without a guest-image migration, not the M2
driver.

`docs/spikes/hyperv.md` is the M0-B runbook for a real Windows 11 host. It has
not been run here because this machine is macOS; the open questions are
HvSocket for full Hyper-V VMs, Gen2/vTPM boot, differencing VHDX, and cleanup.
The Windows spike remains the gate before M3.

`go test ./...` and `go vet ./...` pass; the spike package is excluded on
non-darwin builds.

Refs 01M93S9GT5DEM09SZNQA4CYZSM.
