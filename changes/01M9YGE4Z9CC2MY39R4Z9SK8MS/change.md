---
title: "kvm: remove Cloud Hypervisor support"
state: merged
author: keenan
base: main
head: cb725d0084213556cdf2e80ffb11c25cc9c833f9
head_ref: remove-cloud-hypervisor
created: 2026-12-16T04:05:45Z
merged_base: d79df975177d1f3f1ad921e478e1179982c2162e
merged_head: cb725d0084213556cdf2e80ffb11c25cc9c833f9
merged_by: keenan
merged_at: 2026-12-16T04:34:46Z
---
Removes Cloud Hypervisor support from the product and makes Linux amd64/arm64 the only supported KVM host architectures.

Changes:
- delete `internal/hypervisor/kvm/machine_ch.go` and `internal/runtime/runtime_linux_ch.go`
- add unsupported-architecture stubs so other Linux architectures compile and fail with a clear `linux/<arch> is not supported; Paca supports linux/amd64 and linux/arm64` error instead of requiring an external VMM
- remove `--cloud-hypervisor` / `--virtiofsd` flags and help text, `CreateOptions`/`RunOptions` fields, `hypervisor.Spec`/`run.State` VMM paths, and the Linux lifecycle resolution code
- update `scripts/install-linux-assets.sh`, packaging comments, README, and docs (install, networking, scope, licensing, spikes); historical CH spike measurements are marked historical
- keep the Linux direct backend's in-process virtio-9p share path

Validation:
- `go test ./...`, `go vet ./...`, `go test -race` on kvm/runtime/guestinit
- cross-builds for linux amd64/arm64/riscv64/ppc64le/s390x/loong64 and windows/amd64; unsupported-arch `go vet` passes
- real `/dev/kvm` smoke: `paca run`, `paca create --share` + `exec` writing through a 9p share, and unknown `--cloud-hypervisor` rejection

Refs: #133, #134, #136. This does not close #134 (real arm64 KVM hardware validation) or #136 (Linux snapshot/vTPM/UEFI scope decision).
