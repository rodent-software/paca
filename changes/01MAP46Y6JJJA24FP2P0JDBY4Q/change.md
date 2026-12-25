---
title: "quality: remove spikes and test every platform"
state: merged
author: keenan
base: main
head: d575195c8e9f620ff42442615798d92324f4318a
head_ref: quality/remove-spikes-and-platform-ci
created: 2026-12-25T08:13:52Z
merged_base: 1e45f6d411029f0a69722b65e4d08fc8dbdcc1ed
merged_head: d575195c8e9f620ff42442615798d92324f4318a
merged_by: keenan
merged_at: 2026-12-25T08:23:21Z
---
Remove the obsolete `spike/` harnesses and make the verify workflow run tests on every supported host, on every push and change request.

- Remove `spike/kvm` and `spike/hyperv`; coverage now measures only product code.
- Run native Linux amd64, Linux arm64, macOS arm64 and Windows amd64 verify jobs in `verify.yaml`. Linux jobs require the `linux-kvm` runner, Windows jobs require the `hyperv` runner.
- Add shared Windows/macOS test images and make the Windows tests run natively, including file URL paths, secret ACLs and share mount points.
- Fix Windows HCS runtime issues found by the new job: tolerate an existing DHCP lease, retry transient HvSocket copy errors, order guest stdin after the exec frame, and keep mounted VSMB shares active so an idle Windows 11 guest stays responsive.
- Raise the coverage floor to 50% (actual CI 50.3%) and add broader tests across protocol, guestinit, runtime, secretstore, netgw and build packages.
- Add golangci-lint configuration; both `golangci-lint` and the coverage check run in verify.
