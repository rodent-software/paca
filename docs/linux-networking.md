# Network access and ports

Use NAT when the guest needs outbound connections. Publish a port when
the host needs to reach a TCP service inside the guest. A port mapping
listens on the host's loopback interface.

These examples use the Alpine image from the [quickstart](quickstart.md) on
KVM, macOS, or Hyper-V.

## Give a guest internet access

```sh
paca run paca-quickstart --network nat -- /bin/busybox wget -qO- https://example.com/
```

The command prints the page body. On Linux and macOS hosts, Linux guests
use the network initramfs installed with the
[guest assets](install.md#linux-guest-assets). On Hyper-V, Paca uses the
host's NAT networking. Use `paca ip <run>` to look up the address of a
named VM with NAT enabled.

Linux guests on KVM and macOS VZ use `192.168.127.2`, the gateway and DNS server
use `192.168.127.1`, and `192.168.127.254` reaches host loopback. Each VM has
its own network stack. A macOS guest's default non-policy VZ NAT uses a
`192.168.64.0/24` network instead; use `paca ip <run>` to read its address.

## Reach a guest service from the host

Start a named VM with a port mapping. This example serves a file with Alpine's
BusyBox HTTP server.

```sh
paca create paca-quickstart --name paca-web --publish 8080:80
paca exec paca-web -- /bin/sh -c 'echo hello > /tmp/index.html; /bin/busybox httpd -h /tmp'
curl -fsS http://127.0.0.1:8080/
paca rm paca-web
```

On Windows PowerShell, use `curl.exe` for the HTTP request. The request
returns `hello`. Paca forwards traffic through the guest agent
to guest loopback. The service must listen on `127.0.0.1` or all guest
interfaces. Removing the VM closes the host listener.

## Windows and macOS guests

For a Windows guest, use `--network nat` for outbound access. Use
`--publish 8080:80` to forward host port 8080 to a guest loopback service
on port 80. Publishing works in both network modes.

For a macOS guest, the default network mode is NAT. Use
`paca create <image> --network nat --publish 8080:80` to create a VM and
publish a service. Paca forwards to the guest's NAT address, so bind the
service to that address or to all guest interfaces. With `--policy`, the
guest uses Paca's host netstack over a file-handle network attachment and
published ports are forwarded through the guest agent to guest loopback.

For guests on Hyper-V, the host firewall controls access to services on
the host. For Linux guests on Windows HCS, policy runs (`--policy`) use
`paca-net` over HvSocket and the host netstack gateway instead of the legacy
HCN NAT adapter. The version-matched asset archive includes `paca-net` and
`tun`; `paca assets install-linux --force` refreshes an older manual install.
Windows guest policy runs keep an HCN NAT adapter and enforce the policy with
host-side endpoint ACLs.

## Restrict outbound access

Add `--policy` with `--network nat` to enforce a host-side egress policy and
record allow/deny decisions. Omitting `--policy` keeps the unrestricted NAT
behaviour described above.

```sh
paca run paca-quickstart --network nat --policy closed -- /bin/busybox true
```

See [Egress network policy](network-policy.md) for the rule format, presets,
and how to inspect the per-run decision log with `paca network log <run>`.

To save a guest setup for later workloads, [build an image](build-image.md)
or create a [snapshot](snapshots.md).
