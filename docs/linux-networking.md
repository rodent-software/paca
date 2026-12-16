# Linux networking

Status: N1 and N2 implemented, 2026-12-06. The rootfs write layer is solved
with a guest-side overlay. Port forwarding over the agent and the user-mode
network over virtio-vsock both work; `none` remains the default.

## Constraints

- Install should stay one Paca download. Do not require `passt`, `slirp4netns`,
  `fuse-overlayfs`, a TAP, or root on the host.
- The host may block unprivileged user namespaces. This Ubuntu host does:
  `kernel.apparmor_restrict_unprivileged_userns=1`, and `unshare -Ur` fails on
  `/proc/self/uid_map`.
- Cloud Hypervisor is the historical Linux engine and remains the fallback on
  other Linux architectures; the amd64/arm64 direct KVM VMM provides the same
  guest-initiated vsock transport in-process. Neither engine has a built-in
  user-mode network backend.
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

### N2: user-mode network over virtio-vsock (implemented)

Both engines support **guest-initiated** vsock connections: the guest connects
to CID 2 port 1025. The direct KVM VMM and VZ implement
`hypervisor.GuestNetworkAcceptor` (`ListenGuest`), while the Cloud Hypervisor
fallback listens on `<ch.vsock>_1025`. This avoids a NIC and all host network
privileges.

The implementation uses
[gvisor-tap-vsock](https://github.com/containers/gvisor-tap-vsock) v0.8.9
(Apache-2.0, pure Go, based on gVisor's netstack):

- **Guest:** `cmd/paca-net` creates `tap0`, configures the fixed
  `192.168.127.2/24` address, default route and DNS, dials the host over
  virtio-vsock, and exchanges 2-byte little-endian Ethernet frames.
- **Host:** `internal/runtime/network.go` builds a `VirtualNetwork` with the
  fixed subnet, gateway, DNS and host aliases, listens through
  `GuestNetworkAcceptor` when available (or `<ch.vsock>_1025` for the Cloud
  Hypervisor fallback), and hands accepted streams to
  `VirtualNetwork.AcceptStdio`. Paca compiles the netstack in; there is no
  `gvproxy` process.
- `paca-init` starts `paca-net` only when the kernel cmdline has `paca.net=1`,
  and writes the guest `/etc/resolv.conf`.
- The build produces a base initramfs and a network initramfs. The base has
  `paca-init`, the agent and the virtio/overlay modules; the network image adds
  `paca-net` and the `tun` module. `--network nat` selects the network image,
  so the default path does not carry the TAP forwarder.
- The guest kernel needs the `tun` module; both `tun` and overlay modules are
  in the network initramfs.

The fixed network is `192.168.127.0/24`: gateway/DNS `192.168.127.1`, guest
`192.168.127.2`, and host alias `192.168.127.254` (NAT to `127.0.0.1`).
`--network nat` selects this path; `--network none` remains the default.
`paca ip` reports the guest address. `--publish` still uses the N1 agent path,
so it works with either network mode.

NAT boot measured p50 424 ms / p95 432 ms in the latest ten-run sample on this
host. The host netstack and guest TAP add a few milliseconds on an idle host,
but absolute boot numbers move with host load; the isolated default path uses
the base initramfs and does not start the netstack.

### The same stack on VZ

macOS Linux guests reuse the N2 stack. VZ does not expose Cloud Hypervisor's
unix-socket side channel, so the bridge registers a
`VZVirtioSocketListener` for host port 1025 and wraps accepted guest
connections in a `net.Listener`. `startLinuxNetwork` uses that listener; the
guest still runs `paca-net` with the fixed
`192.168.127.0/24` addresses, and `--publish` still takes the agent path. The
base module set includes `vmw_vsock_virtio_transport` and, on arm64,
`virtio_mmio`; x86_64 uses the built-in virtio-pci transport. The same
initramfs boots on VZ and KVM.

## Implementation order

1. **Done:** N1 (`--publish` over the agent) works independently of the full
   stack, including `paca run` and `paca create`/`exec`.
2. **Done:** the guest network forwarder is in the Linux initramfs and starts
   from `paca-init` only when the cmdline asks for networking.
3. **Done:** the host netstack lives in `internal/runtime/network_linux.go` and
   configures the fixed subnet, gateway, DNS and vsock listener.
4. **Done:** the guest interface is configured statically by `paca-net`, and
   `paca-init` writes `/etc/resolv.conf`.
5. **Done:** `--network nat` and `ip` are real; `none` remains the default for
   isolated jobs.
6. **Verified:** outbound TCP, UDP DNS and HTTP, a published server, create/exec
   teardown, and two concurrent NAT VMs with independent netstacks.

## Why not make passt a dependency now

Passt would be the least code, but it is not portable to this host without
weakening host policy: its sandbox needs unprivileged user namespaces, which
AppArmor blocks here. Bundling it would also add a GPL-2.0+ binary and a second
process to supervise. The vsock design needs no host privileges and no
privileged helper, which matches Paca's "one download, no setup" goal.
