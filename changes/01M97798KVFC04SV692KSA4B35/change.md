---
title: "Remove the spike harness and tidy the release tree"
state: merged
author: keenan
base: main
head: ac4c2dee55a9119d9d2e35c8fab7d2bd865f5512
head_ref: release-cleanup
created: 2026-12-07T03:03:16Z
merged_base: 01f6aa6fefc41eccd90966bf6b58286e22f89a40
merged_head: 213303181c53bd0f46f527d0440e67f33218046e
merged_by: keenan
merged_at: 2026-12-07T03:04:58Z
---
Tidy the tree before the first alpha.

Removed:

- `spike/linux` (S0 engine harness)
- `spike/vz` (S2 VZ harness)
- `Scripts/spike-linux.sh`, `Scripts/spike-vz.sh`
- `Scripts/build-linux-tpm-guest.sh`

Changed:

- `Scripts/build-linux-guest.sh` now builds only the product assets:
  kernel/modules, `cmd/paca-init` initramfs, network initramfs and scratch disk.
- macOS entitlements move to `packaging/macos.entitlements`.
- `Scripts/install-vole-runner.sh` accepts an installed `paca` on `PATH` and
  only falls back to `.build/paca-go` for a source checkout.
- `Examples/oci-caller` is renamed to `Examples/runc-caller` to match the
  runc-compatible surface rather than implying OCI image support.
- Historical spike docs carry a note that the harness was removed.

Kept in the repo, out of the release bundle:

- `Scripts/` for builds and runner install
- `Examples/` for Pacafiles and the Xcode workflow
- `bench/` for the checkout probe and measurements

`go test ./...`, `go vet ./...` and shell syntax checks pass.
