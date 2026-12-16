---
title: "runtime: add Windows amd64 guests on Linux KVM"
state: merged
author: keenan
base: main
head: a21daa28c2ecc4f7df4f62ba8c0d2ada25829b4f
head_ref: issue/116-linux-kvm-windows
created: 2026-12-16T16:45:13Z
merged_base: b1732ba3f2241482c6c06466f47090b705890747
merged_head: a21daa28c2ecc4f7df4f62ba8c0d2ada25829b4f
merged_by: keenan
merged_at: 2026-12-16T20:14:39Z
---
Implements the Linux KVM side of #116 for prepared `windows/amd64` raw and VHDX disk images. Linux rootfs guests stay on the in-process direct KVM VMM; Windows disk guests use a host-provided QEMU compatibility backend under KVM because the direct VMM has no UEFI/ACPI/PCI/vTPM model yet.

What this adds:

- `internal/hypervisor/kvm`: QEMU-backed Windows machine under KVM with q35/OVMF, Secure Boot firmware selection (SMM + secure pflash), per-run qcow2 overlays, per-run EFI variable store, optional `swtpm` vTPM (`tpm-tis`), `vhost-vsock` agent transport and QMP shutdown/cleanup. Windows guest CID uses the existing random/PACA_GUEST_CID allocation.
- `internal/agent`: Windows guest agent falls back to AF_VSOCK through the virtio-win `viosock` driver when HvSocket is unavailable, so one prepared image works on HCS, macOS VZ and Linux KVM.
- `internal/runtime`: Linux `run`/`create`/`exec`/`cp`/`ip`/`commit`/`--publish` lifecycle for Windows disks, QEMU user-mode NAT at `192.168.127.2` (gateway `192.168.127.1`), Windows `tar.exe` copy-in/out, EFI-variable capture and format-preserving image commit.
- `internal/image` + `artifact`: explicit raw Windows disk support (`disk.img` + ordinary disk chunks) with `EffectiveDiskFormat` defaults, platform-matrix validation for Linux KVM Windows cells, and raw/VHDX acceptance only on supported host/backend cells. Windows VHDX remains accepted by HCS; Windows raw remains accepted by macOS VZ; wrong architectures/formats are refused before boot.
- `cmd/paca`: Linux `--vtpm` on `create`, Windows marker support in `image prepare`, and `capabilities` reporting Windows/vTPM readiness from host tools/device access.
- Docs in `docs/windows.md`, `docs/scope.md`, `docs/install.md`, `docs/licensing.md`, `docs/artifacts.md`, `docs/spikes/direct-kvm.md`, README, plus `scripts/linux-kvm-windows-proof.sh`.

Refusals and limitations on this cell:

- `--share`, `--snapshot`, warm pools and the Windows Pacafile builder are refused on Linux KVM for now.
- `--vtpm` / `"vtpm": true` refuses before boot when `swtpm` is missing; `/dev/kvm` and `/dev/vhost-vsock` access is checked before any run directory is created with an actionable error.
- Windows guests on Linux KVM require a `windows/amd64` image on a `linux/amd64` host; arm64 Windows and other host architectures are refused before boot.
- The live Windows boot measurement has not been run here: this host has no licensed Windows image, no `swtpm`, and `/dev/vhost-vsock` is root:kvm without an ACL. `scripts/linux-kvm-windows-proof.sh` is the runnable proof for that host cell, and #116 stays open until it is run and the cold-boot number recorded.

Validation performed:

- `go test ./...`, `go vet ./...`
- `go test -race -count=1 ./internal/hypervisor/kvm ./internal/runtime ./internal/agent`
- Windows `amd64` build + vet; Linux cross-build/vet for `amd64`, `arm64`, `riscv64`
- Real Linux rootfs `/dev/kvm` smoke (`paca run ... echo linux-ok`)
- CLI smoke: raw Windows import/prepare/inspect, artifact save/pull round-trip with `nvram.bin`, clear refusals for missing `/dev/vhost-vsock`, missing `swtpm`, `--share`, and `windows/arm64`; no run directory left behind
- QEMU command line parsed by host `qemu-system-x86_64` through firmware/disk/netdev/vhost-vsock setup; fails only at the expected `/dev/vhost-vsock: Permission denied`
- `scripts/linux-kvm-windows-proof.sh` shell syntax and preflight checks
