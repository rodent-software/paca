# Go/VZ spike (S2)

> Historical note: the spike harness (`spike/vz` and `Scripts/spike-vz.sh`) was
> removed after its decisions landed. The commands below are reproduction notes
> for the original measurements; the product path is the `paca` runtime.
Status: **passes on this Mac** (`MacBookPro18,1`, M1 Pro, macOS 26.6.2).

The spike is `spike/vz`, built and signed by `Scripts/spike-vz.sh`. It boots a
clone of an existing prepared image, connects to the guest agent over
virtio-vsock, runs a command, and optionally mounts a host directory over
virtiofs. It is not on the runtime path.

## What it proved

| Check | Result |
| --- | --- |
| Existing `tahoe-base` image boots through Paca's own VZ bridge | yes |
| Agent handshake over vsock | yes, protocol 1 |
| Command and exit status | `sw_vers -productVersion` returned `26.6.2`, status 0 |
| `network: none` | no `en0`; `ifconfig -l` was `lo0 gif0 stf0 anpi0 en1` |
| VZ NAT | `en0` present with the image's MAC address |
| virtiofs directory share | marker file read from the mounted host directory |
| Clone from prepared image | `cp -c -R`, temporary run removed afterwards |
| Boot to agent | 6.5–6.8 s on this host |

Representative runs:

```sh
# no network, existing agent
Scripts/spike-vz.sh --network none --json

# no en0 with network: none
Scripts/spike-vz.sh --network none --command 'ifconfig -l' --json

# NAT adds en0
Scripts/spike-vz.sh --network nat \
  --command 'ifconfig -l; /sbin/ifconfig en0 | head -3' --json

# virtiofs share
mkdir -p /tmp/paca-spike-share
printf 'shared\n' > /tmp/paca-spike-share/marker
Scripts/spike-vz.sh --network none \
  --share /tmp/paca-spike-share:pacashare:/tmp/paca-spike-mount \
  --command 'cat /tmp/paca-spike-mount/marker' --json
```

The share run printed `shared`; the `network: none` run printed `lo0 gif0 stf0
anpi0 en1`, with no `en0`. The NAT run printed `... en0` and the image's
`9e:df:0d:1a:6f:d2` address.

## What this means

`internal/hypervisor/vz` covers the macOS pieces the runtime manager needs:
macOS platform configuration, machine identifier, auxiliary storage, VZ disk
attachment, virtio-vsock as a `net.Conn`, NAT, entropy and directory sharing.
It is Paca's own Objective-C bridge; there is no third-party VZ Go package in
`go.mod`. The Go runtime keeps the current agent protocol and prepared-image
layout, so no guest-image migration is needed.

The spike does **not** cover:

- serial logging or guest console;
- graceful stop through the agent instead of `VZVirtualMachine.Stop`;
- signal forwarding through the spike;
- concurrent VMs;
- a control daemon or run-state persistence;
- image preparation or commit.

Those belong to the S2 runtime, where the spike becomes `internal/hypervisor/vz`.

## Notes for the real driver

- The bridge needs cgo and a signed binary with
  `com.apple.security.virtualization`; `Scripts/spike-vz.sh` does both.
- The host must be built on macOS; Windows cross-builds must exclude the VZ
  package.
- The spike uses destructive `Stop` after the command. The real driver should
  ask the agent to shut down, wait, and only then stop the VM.
- `Scripts/spike-vz.sh` uses a unique temporary binary so concurrent spike runs
  do not race on codesign.
