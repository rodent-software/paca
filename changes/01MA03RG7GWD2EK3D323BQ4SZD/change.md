---
title: "spike: add in-process CoW disk overlay and commit"
state: merged
author: keenan
base: main
head: ab443146d5713079006567191fb770621207b9e7
head_ref: issue/158-disk-overlay
created: 2026-12-16T19:02:42Z
merged_base: 9e487bf2255c19b226a26ac4f54d893485207bf1
merged_head: ab443146d5713079006567191fb770621207b9e7
merged_by: keenan
merged_at: 2026-12-16T20:19:16Z
---
Next #158 spike stage, stacked on #168: per-run in-process copy-on-write disk overlay and commit with no `qemu-img`.

Result on the host:

```
uefi-spike: exits=150546 elapsed=0.954s serial=20033 bytes marker=false poweroff=true varsDirty=true pflash reads=33402 writes=10847 overlayDirty=1 vsock accepted=1 echoes=1 tx=4 rx=2 signals=6 errors=0 net tx=6 rx=6 ctrl=0 tcp=1 signals=12 errors=0
uefi-spike: exits=146874 elapsed=0.969s serial=20033 bytes marker=false poweroff=true varsDirty=true pflash reads=33402 writes=7999 vsock accepted=1 echoes=1 tx=4 rx=2 signals=6 errors=0 net tx=6 rx=6 ctrl=0 tcp=1 signals=12 errors=0
direct-KVM OVMF/PCI/virtio-blk overlay+commit/virtio-vsock/virtio-net/netstack-NAT boot + ACPI S5 poweroff + EFI vars OK
```

What this adds:

- `spike/windows-kvm/overlay.go`: raw CoW overlay with a 4 KiB `PACAOVL1` header (version, cluster size, logical size, data offset, bitmap size), cluster allocation bitmap, and 64 KiB clusters. Reads from unallocated clusters go to the read-only base; first write to a cluster copies the base cluster (or zero-fills beyond EOF) then writes payload; `Sync` persists bitmap+data; `Commit` streams the merged logical raw image to a new file without modifying base or overlay.
- `virtio-blk-pci` now talks to a `blockDisk` interface (`*os.File` wrapper or overlay); existing constructor compatibility kept.
- New flags `-disk-overlay <path>` and `-disk-commit <path>` (commit requires overlay).
- Proof script boot 1 uses the base disk + new overlay + commit output, then checks: base disk has no guest write, overlay exists, committed image has the guest sector-1 write plus original sector-0 magic and sector-2 marker. Boot 2 uses the committed image directly as `-disk` alongside the saved EFI vars.
- Unit tests for overlay read/write, partial-cluster preservation, cross-cluster writes, base immutability, sync/commit, and range validation.
- Docs updated (`docs/spikes/direct-kvm-windows.md`), including that this is spike-only/not qcow2/VHDX, metadata is not crash-atomic, no discard/resume/snapshot APIs, and first writes copy a full cluster.

Still pending for #158: TPM TIS/CRB (host has no swtpm; guest kernel has CONFIG_TCG_TPM unset) and Secure Boot/SMM validation (recorded finding: `OVMF_CODE_4M.secboot.fd` stalls before serial without SMM, while the non-secure image needs no SMM).

Validation: `go test ./...`, `go vet ./...`, `go test -race -count=1 ./spike/windows-kvm`, cross-builds (linux amd64/arm64/riscv64, windows amd64), `gofmt -l`, `git diff --check`, `sh -n`, and the runnable two-boot proof script.

Refs #158, #168.
