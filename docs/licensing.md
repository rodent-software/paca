# Licensing

Status: audit of the S0 engine choice, updated when the x86_64/arm64 direct KVM
VMM replaced Cloud Hypervisor. This is an engineering summary, not legal
advice; have counsel review the release bundle and EULA before a commercial
ship.

## Direct KVM VMM (x86_64 and arm64)

On `linux/amd64` and `linux/arm64` Paca now boots guests with its own in-process
VMM and virtio-9p file server in `internal/hypervisor/kvm` using only `/dev/kvm`,
Go's standard library, and `golang.org/x/sys/unix` (BSD-3-Clause, already in
Paca's permissive Go module graph). No Cloud Hypervisor or `virtiofsd` binary is
required or shipped for those paths, so the CH notices and MPL-2.0 source-offer
obligations below no longer apply to a pure x86_64/arm64 Linux bundle. Other
Linux architectures still compile the Cloud Hypervisor fallback
(`machine_ch.go`) and need the CH and virtiofsd audits if that fallback is
distributed.

## Engines

| Component | License | Fit |
|---|---|---|
| Cloud Hypervisor v55.0 | `Apache-2.0 AND BSD-3-Clause` | permissive; chosen engine |
| QEMU | GPL-2.0 (some LGPL/BSD parts) | host-provided fallback only; do not bundle without GPL compliance |
| Firecracker | Apache-2.0 | permissive; excluded on technical grounds |

Paca invokes Cloud Hypervisor as a separate process. It does not link CH into
Paca, so CH's licenses do not reach Paca's own source.

## Cloud Hypervisor dependency audit

Audited the upstream `v55.0` release tarball
(`cloud-hypervisor-v55.0.tar.xz`, SHA-256
`20cdf2d0cc5ff73d35ee978dab352563ccac78f83d14c686e204c07497771208`),
which vendors all 264 dependency crates. The production graph was resolved
with:

```sh
cargo tree -p cloud-hypervisor --edges normal --offline
cargo tree -p cloud-hypervisor --target aarch64-unknown-linux-gnu \
  --edges normal --offline
```

Findings for the binaries Paca would ship:

- **No GPL, AGPL, or LGPL** in the production graph.
- **`epoll` 4.4.0 is MPL-2.0** and is compiled into both the x86_64 and aarch64
  binaries (`net_util`, `rate_limiter`, `virtio-devices`, `vmm`).
- **`fdt` 0.1.5 is MPL-2.0** and is additionally compiled into the aarch64
  binary through `arch`.
- `option-ext` (MPL-2.0), `open-enum` (Apache-2.0, with a `NOTICE`), and
  `r-efi` (`MIT OR Apache-2.0 OR LGPL-2.1-or-later`) are vendored but are not
  in the production graph. `r-efi`'s LGPL option is not selected.
- Everything else is MIT, Apache-2.0, BSD-2/3-Clause, ISC, 0BSD, Unlicense,
  Zlib, or Unicode-3.0.

The main CH crate declares `Apache-2.0 AND BSD-3-Clause`; both are permissive.
The source tree is REUSE-style with `LICENSES/Apache-2.0.txt`,
`LICENSES/BSD-3-Clause.txt`, and `LICENSES/CC-BY-4.0.txt`. The CC-BY-4.0 text
covers documentation, not the binary.

MPL-2.0 is file-level copyleft. It does **not** require Paca's own code to be
open-sourced, but a release that contains `epoll`/`fdt` must:

- include the MPL-2.0 text and the crates' copyright notices;
- make the source of those MPL-covered files available (the CH release tarball
  already vendors them; a stable URL or written offer is needed if Paca ships
  only the binary);
- not restrict recipients' MPL rights in Paca's EULA; and
- publish any modifications Paca makes to those crates.

## What a CH release bundle needs

- `LICENSES/Apache-2.0.txt` and `LICENSES/BSD-3-Clause.txt` from CH.
- A generated `THIRD-PARTY-NOTICES` covering the production graph, including
  the MPL-2.0 text and the `epoll`/`fdt` attributions.
- A `THIRD-PARTY-SOURCES`/`SOURCE-OFFER` note with the exact CH tarball URL,
  version and checksum, or the vendor sources themselves.
- The exact CH version and a verified binary checksum. Pin the downloaded
  `cloud-hypervisor-static` asset or build from the tarball.
- If Paca patches CH, keep the patches and state the changes, as Apache-2.0
  requires.

## Adjacent components

- **Guest networking:** `github.com/containers/gvisor-tap-vsock` v0.8.9 and
  the gVisor netstack it uses are Apache-2.0. Supporting production modules
  are permissive: `vishvananda/netlink`, `google/btree`, `inetaf/tcpproxy`
  (Apache-2.0); `songgao/water` (BSD-2-Clause); `insomniacslk/dhcp`,
  `miekg/dns`, `u-root/uio` and `golang.org/x/*` (BSD-3-Clause);
  `sirupsen/logrus` and `mdlayher/*` (MIT); and `apparentlymart/go-cidr`
  (MIT). No GPL/AGPL/LGPL is added to the production Go graph. The design
  keeps networking in Paca instead of adding the GPL-2.0+ `passt` daemon (see
  [linux-networking.md](linux-networking.md)).
- **virtiofsd:** only the Cloud Hypervisor fallback for Linux architectures
  other than amd64/arm64 needs the Rust virtiofsd (1.13.x, the Ubuntu package),
  which is `Apache-2.0 AND BSD-3-Clause`. The old C virtiofsd from QEMU is
  GPL-2.0; do not substitute it when bundling. The direct KVM backends use the
  in-process Go virtio-9p server and do not ship or require virtiofsd.
- **vTPM:** `swtpm` and `libtpms` are BSD-3-Clause.
- **Guest Linux kernel:** GPL-2.0. The syscall note covers user-space programs,
  not the kernel binary. If Paca distributes a kernel, it must provide the
  corresponding source or a written offer.
- **Historical spike initramfs:** the removed S0 harness used a static
  busybox (GPL-2.0). The product initramfs (`scripts/build-linux-initramfs.sh`)
  contains `paca-init`, the agent and, in the network variant, `paca-net`;
  neither contains busybox. OCI rootfs images are pulled by the user and are
  not Paca's distribution.
- **QEMU fallback:** invoke a host-installed QEMU, or treat a bundled QEMU as a
  GPL-2.0 distribution with the corresponding source obligations.
- **Paca itself:** source code is licensed under Apache-2.0; see `LICENSE` and
  `NOTICE`. CH's permissive licenses remain compatible with that choice.

## Release checklist

- [ ] Pin the CH version and verify the release checksum.
- [ ] Generate notices from the production `cargo tree`, not from every
      vendored crate.
- [ ] Include the Apache-2.0, BSD-3-Clause, and MPL-2.0 texts.
- [ ] Publish MPL source availability for `epoll` (and `fdt` on aarch64).
- [ ] Keep QEMU host-provided unless GPL compliance is in place.
- [ ] Review the guest kernel/initramfs distribution separately.
- [ ] Generate Go module notices for the host binary, including
      `gvisor-tap-vsock`, gVisor, netlink and their transitive modules.
- [ ] Have counsel review the final notice bundle and EULA.
