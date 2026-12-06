# Linux networking

Status: N1 implemented, 2026-12-06. The rootfs write layer is solved with a
guest-side overlay. Port forwarding over the agent is implemented; the
user-mode NAT stack (N2) remains.

## Constraints

- Install should stay one Paca download. Do not require `passt`, `slirp4netns`,
  `fuse-overlayfs`, a TAP, or root on the host.
- The host may block unprivileged user namespaces. This Ubuntu host does:
  `kernel.apparmor_restrict_unprivileged_userns=1`, and `unshare -Ur` fails on
  `/proc/self/uid_map`.
- Cloud Hypervisor is the Linux engine. It has no built-in user-mode network
  backend.
- Guest services should be reachable from the host, and normal workloads
  should get outbound DNS/TCP/UDP without a host network setup.

## Options

| Option | Verdict |
|---|---|
| Host TAP + NAT | No. Requires `CAP_NET_ADMIN`; `TUNSETIFF` is EPERM here and the user-namespace route is blocked. |
| `passt` vhost-user | No as a default. It is rootless in principle and CH supports vhost-user-net, but passt's own sandbox needs unprivileged namespaces; a locally extracted passt failed with `Failed to detach isolating namespaces`. It is also GPL-2.0+ and one more binary. |
| `slirp4netns` + a TAP fd | No. Also needs user namespaces and a TAP plumbing path. |
| QEMU user-mode networking | It works rootless (`-netdev user`: DHCP, DNS, NAT, port forwards), but it forces booting QEMU. Measured Alpine boot was 764 ms p50 / 857 ms p95 vs CH at 354 / 381 ms, so it misses the Linux budget. QEMU is GPL-2.0 and remains the compatibility fallback, not the primary engine. |
| Port forwarding over the agent/vsock | Yes, as the first step. No external tools; exposes guest loopback services only. |
| Full user-mode network over virtio-vsock | Yes, recommended. No host privileges and no external daemon; the network stack lives in Paca and the guest forwarder is an initramfs asset. |

## Recommended design

### N1: port forwarding over vsock (implemented)

The agent protocol has a dial request and the host uses one connection per
forwarded TCP stream. For each host listener from `--publish <host>:<guest>`:

1. Paca accepts a TCP connection on the host.
2. It opens one control/agent connection and asks the agent to dial
   `127.0.0.1:<guest>`.
3. The agent splices bytes between the guest TCP socket and the vsock stream.

This covers the common case of a server inside the VM. It does not give the
guest outbound network access, DHCP, DNS, UDP or a guest IP. `ip` cannot return
a meaningful address unless a separate network backend exists.

The current implementation binds the host listener on `127.0.0.1`, accepts
TCP, opens a fresh agent connection for each stream, and asks the agent to
connect to `127.0.0.1:<guest-port>` in the guest. The agent only dials loopback.
The guest `/` is brought up by `paca-init` so container images can use
127.0.0.1. Multiple concurrent host connections work; the forwarders are closed
with the run.

### N2: user-mode network over virtio-vsock

Cloud Hypervisor supports **guest-initiated** vsock connections: the guest
connects to CID 2 port N, and the host listens on
`<ch.vsock>_N`. This avoids a NIC and all host network privileges.

Use [gvisor-tap-vsock](https://github.com/containers/gvisor-tap-vsock)
(Apache-2.0, pure Go, based on gVisor's netstack):

- Guest: a small forwarder creates a TAP/TUN device, obtains an address by
  DHCP, and exchanges Ethernet frames with the host over vsock. The existing
  `gvforwarder` does exactly this with the stdio/hyperkit 2-byte framing.
- Host: Paca serves the same stream, consumes the `POST /connect` handshake,
  and hands the connection to `VirtualNetwork.AcceptStdio`. The virtual network
  provides DHCP, DNS, NAT and port forwarding.
- CH's guest-initiated socket is `ch.vsock_<port>` on the host; the guest uses
  `vsock://2:<port>/connect`.

This keeps the install simple:

- `paca` compiles the host network stack in; there is no `gvproxy` process.
- The guest forwarder is embedded in Paca's Linux initramfs, next to
  `paca-init` and the agent.
- Cloud Hypervisor, virtiofsd, the kernel and the initramfs remain the only
  assets. They can ship in one release archive; no host package manager is
  needed.
- The guest kernel needs the `tun`/`tap` and `overlay` modules; both can be in
  the Paca initramfs.

The costs are binary size, a Go/toolchain bump if the current
gvisor-tap-vsock release requires it, and a larger security surface in the host
netstack. Those are preferable to requiring a privileged host network setup.

## Implementation order

1. **Done:** N1 (`--publish` over the agent) works independently of the full
   stack, including `paca run` and `paca create`/`exec`.
2. Add the guest network forwarder to the Linux initramfs and start it from
   `paca-init` only when the cmdline asks for networking.
3. Add the host netstack to `internal/hypervisor/kvm` or a sibling package.
   Configure a fixed private subnet, gateway, DNS and the `--publish` mappings.
4. Set up the guest interface from the agent (`ip link`, address/route,
   `/etc/resolv.conf`) or let the forwarder's DHCP do it.
5. Make `--network nat` and `ip` real; keep `none` as the default for isolated
   jobs.
6. Test outbound TCP/UDP/DNS, a published server, two concurrent VMs, and
   teardown with no leftover sockets or forwarders.

## Why not make passt a dependency now

Passt would be the least code, but it is not portable to this host without
weakening host policy: its sandbox needs unprivileged user namespaces, which
AppArmor blocks here. Bundling it would also add a GPL-2.0+ binary and a second
process to supervise. The vsock design needs no host privileges and no
privileged helper, which matches Paca's "one download, no setup" goal.
