---
author: keenan
created: 2026-12-15T22:34:18Z
reply_to: ""
---
Implemented in #131 (`34c337e`, merged to `main`). Verified live on `rodent-2` (Windows 11 Pro 10.0.26300, non-elevated Hyper-V Administrators); CI verify passed and zero HCS systems remained.

Completed:
- **HCN NAT networking and guest network configuration**: Linux HCS machines now attach `NetworkAdapters.Default` with a per-run HCN endpoint. `paca-init` detects `paca.net_transport=hcn`, brings up the Hyper-V synthetic NIC over netlink (hv_netvsc is built into Alpine `linux-virt`), adds the endpoint IP/prefix and default route, and writes gateway + `8.8.8.8` to `/etc/resolv.conf`. `paca ip` works, `paca gc` cleans endpoints from killed runs, and the shared `paca-nat` network/adapter is deleted with the last endpoint. `--network nat` works on `paca run`, `paca create`, build/setup runs; `--publish` still uses the agent loopback forwarder and was verified with NAT. Measured Linux NAT boot **1.323 s**; concurrent creates got `.2`/`.3`; `wget https://example.com` succeeded through NAT.
- **Host directory shares (`--share`)**: HCS Linux machines support multiple Plan9 shares (transport 50001, user shares 50002+). The runtime writes `paca-shares.json` into the transport share; `paca-init` reads it after rootfs extraction and mounts each share over AF_VSOCK/9p before chroot, honoring `:ro` with `MS_RDONLY`. Guest defaults are `/workspace`, then `/paca/<tag>`, with explicit absolute Linux guest paths accepted (CLI Windows parser accepts POSIX guest paths and runtime remaps host-parser defaults). Share mounts are excluded from image commit. Verified rw host updates in guest, guest writes visible on host, read-only writes fail with `Read-only file system`, one-shot `paca run --network nat --share` works, and commit excludes share contents.
- **Linux rootfs warm pool**: `--pool` now works for Linux rootfs images with `--network none` (`paca pool fill --image <image>`, `paca create --pool`). Pool fingerprint covers `rootfs-layers/*.tar.gz`; `Remove`/`Stop`/`GC` lease handling works for Linux slots. Measured fill **1.718 s**, warmed claim **187 ms**, drain **399 ms**; `--pool --network nat` is rejected before state creation and shares/publish cold-boot without claiming.
- **Tests/docs**: HCS Linux network adapter/multi-share config tests, runtime share validation/spec/commit-exclusion/cmdline tests, CLI POSIX share parsing, guest init mountpoint validation, Linux pool profile/fingerprint tests; `docs/windows.md`, `docs/pacafile.md`, `docs/scope.md` and README updated. Live checks all ended with zero HCS systems and no `paca-nat` network.

Still open in this issue:
- Linux snapshot/restore (HCS saved state on a direct-boot Linux guest; currently `--snapshot`/`paca snapshot create` rejected for Linux).
- `--rootfs disk` scratch storage (currently `memory`/`copy` in guest tmpfs only).
- Linux step caching on Windows (currently disabled/logged; `build.caches` rejected; `build.network` still must be `none` for Linux builds).
- vTPM/UEFI-style firmware for Linux HCS guests (not implemented; rejected).
