# Egress network policy

`--network nat` alone gives a guest unrestricted outbound access to anything the
host can route. Add `--policy` to filter the guest's outbound IP traffic by
destination address, port and protocol on the host:

```sh
paca run paca-quickstart --network nat --policy closed -- /bin/busybox true
```

An image built from a Pacafile with `image.policy` carries its own default
policy. When networking is enabled with `--network nat`, that embedded policy is
applied automatically as the lowest-precedence layer; see
[Image default policies](#image-default-policies). `--network none` remains the
only no-network mode; it has no interface for a policy to control, and
combining it with `--policy` is an error.

Policy is a host-enforced L3/L4 egress filter, not a substitute for VM
isolation. It does not restrict `--share`, `--publish`, or the guest's ability
to run code. Paca does not inspect DNS names, TLS SNI, HTTP hosts, payloads or
request paths; domain allowlists are not part of the policy model. Use IP
addresses or CIDR prefixes in rules and keep the allowed destinations explicit.

## Supported cells

Host-enforced policy runs are supported for:

- Linux guests on Linux KVM
- Linux guests on macOS VZ
- macOS guests on macOS VZ (`VZFileHandleNetworkDeviceAttachment` + the same
  netstack gateway)
- Linux guests on Windows HCS (HvSocket + `paca-net` netstack, the same
  policy gateway as KVM/VZ)
- Windows guests on Windows HCS (HCN endpoint ACL)

Other cells reject `--policy` with a clear error rather than running without
enforcement:

- Pacafile builds and snapshot restores that do not support the option

### macOS VZ notes

A macOS policy run replaces Virtualization.framework's host NAT attachment
with `VZFileHandleNetworkDeviceAttachment` connected to the per-run host
netstack gateway. Paca configures the guest with the gateway's fixed network:
address `192.168.127.2` and gateway/DNS `192.168.127.1`. If the file-handle
attachment cannot be created or fails to
validate, the run fails before boot instead of silently falling back to host
NAT.

Published ports on a macOS policy run are forwarded through the guest agent to
guest loopback, so bind the service to `127.0.0.1` or all interfaces. The
legacy no-policy macOS NAT path is unchanged and still forwards to the guest's
NAT address.

### Windows HCS notes

Linux guests on Windows HCS use the same netstack gateway as KVM/VZ over an
HvSocket connection from `paca-net`. Reinstall the Linux guest assets with
`paca assets install-linux --force` after upgrading so the initramfs contains
`paca-net` and `tun`. They write full per-flow TCP/UDP decisions to
`network.jsonl`.

Windows guests on Windows HCS use a dedicated per-run HCN NAT network and a
host-side endpoint ACL compiled from the policy. There is no proxy or
proxy-variable configuration: TCP and UDP traffic is filtered directly by
destination IP, port and protocol, so arbitrary non-HTTP TCP and UDP clients
work through explicit IP/port rules. The run's gateway DNS resolver is always
reachable for name resolution; DNS itself is not policy-filtered. HCN does not
expose per-flow ACL decision logs, so a Windows guest policy run's
`network.jsonl` records the `policy.load` event but not individual connection
decisions.

## Policy files

A policy is YAML (JSON is also accepted because it is valid YAML). Policies are
compiled on the host before boot. Version 1 looks like this:

```yaml
version: 1
default: deny
rules:
  - id: internal-mirror
    action: allow
    ip: 10.20.0.0/16
    ports: [443, 80]
    protocols: [tcp]
  - id: internal-dns
    action: allow
    ip: 10.20.0.53
    ports: [53]
    protocols: [udp, tcp]
  - id: block-admin
    action: deny
    ip: 10.20.1.0/24
    ports: [22]
    protocols: [tcp]
```

Rules:

- `version` must be `1` (omitted means `1`).
- `default` is `allow` or `deny` and applies when no rule matches.
- `action` is `allow` or `deny`.
- Every rule has an `ip` selector: a literal IPv4/IPv6 address or a CIDR
  prefix. A literal is treated as `/32` or `/128`. `0.0.0.0`, `::`, and
  wildcard prefixes are rejected; use `default` for an all-destinations
  decision.
- `ports` is required: a port, a range such as `8000-8100`, or a YAML list.
- `protocols` is required: one or both of `tcp`, `udp`.
- `id` is optional but must be unique within one policy file. It is recorded in
  the decision log.
- `domain` and `host_loopback` selectors are not supported. A policy containing
  either is rejected.

Explicit `deny` always wins over `allow`, in the same file or in any layer. For
every destination, every layer must allow the connection: a layer with
`default: deny` only permits destinations matched by one of its allow rules.
This means an administrator's default-deny cannot be widened by a project
file, kit, or CLI flag.

## Presets

Pass a preset name instead of a file path. Presets are versioned built-in
policies:

- `closed`: default deny with no allow rules. Internal DHCP/DNS plumbing still
  works, but the guest cannot reach any external destination until a policy
  adds an allow rule.
- `open`: default allow with no implicit denies, while still writing the
  full decision log.

Repeat `--policy` to layer sources; order records the layers, but the merge is
monotonic (explicit deny wins and every layer must allow):

```sh
paca run paca-quickstart --network nat \
  --policy closed --policy ./allow-mirror.yaml -- /bin/busybox true
```

The effective policy is written to `network-policy.json` in the run directory
with a SHA-256 digest. A named run's daemon reloads that snapshot, so later
edits to the source files do not change a running run.

## Image default policies

A Pacafile can embed a default policy next to the image:

```yaml
image:
  policy: closed                 # preset, or a path such as policies/agents/opencode.yaml
```

The policy document is stored as a content-addressed
`application/vnd.paca.policy.v1+yaml` blob in the image manifest, so pulling or
pushing the image distributes the policy with it without putting it in the
guest rootfs. `Pacafile.lock` records the policy digest, and
`paca image inspect` shows the loaded image's default policy digest.

At run time:

- The embedded default applies only when `--network nat` is used. It is the
  first policy layer, so explicit `--policy` layers and admin/project policy
  layers are applied on top and cannot weaken it: explicit denies still win
  and restrictive defaults in the image policy remain binding.
- `--no-image-policy` disables the image default for that run (for example to
  use only a different policy you supply). If no other policy remains, the run
  has no network policy.
- `--network none` ignores the image default; there is no network to filter.
- Missing or invalid embedded policy data fails before the guest boots.
- Policy runs, including runs whose policy comes only from the image default,
  do not use warm pools.

`paca run image --network nat` therefore uses the image's default policy
with no extra flags. Use `--policy` to add site-specific rules and
`--no-image-policy` only when deliberately replacing the publisher's default.

## Host loopback, publish, and shares

Non-policy `--network nat` runs on KVM and macOS VZ expose the virtual address
`192.168.127.254` as host loopback (`127.0.0.1`). Policy runs do not provide
that host-loopback forward: the L3/L4 policy gateway only forwards destinations
matched directly by policy rules, and guest access to host loopback is not an
L3/L4 policy feature. Policy runs on Windows HCS cells likewise do not forward
host loopback. The internal gateway and DNS resolver remain reachable for boot
and policy enforcement; they are not arbitrary host services.

`--publish <host-port>:<guest-port>` is host-to-guest ingress and is unaffected
by egress policy. It still listens only on host loopback. `--share` is a
filesystem transport outside the network policy boundary; use read-only or
workspace controls when sharing with untrusted agents.

## Inspect decisions and diagnose blocks

Each policy run appends JSON Lines to `network.jsonl`:

```json
{"v":1,"ts":"2026-12-18T17:30:12.123Z","run":"job-1","event":"tcp.connect","action":"deny","proto":"tcp","dst_ip":"203.0.113.10","port":443,"reason":"default","policy":"sha256:..."}
```

For a named run, read it with:

```sh
paca network log job-1
```

A one-shot `paca run` prints the path of its preserved log under
`$PACA_HOME/audit/network/` when the run finishes. Use `--keep` if you want the
copy in the run directory as well.

Useful fields:

- `action`: `allow`, `deny`, or `error`
- `event`: `policy.load`, `tcp.connect`, `udp.flow`, or an error
- `dst_ip` / `port` / `proto`: destination metadata
- `reason`: `rule` or `default`
- `rule` and `layer`: the matched rule id and policy source
- `policy`: the effective policy digest

Common blocks:

- A TCP or UDP denial with `reason: "default"` means no allow rule matched the
  destination address, port and protocol. Add an `ip` rule for the address or
  range (and port/protocol), or use `open` for a migration test.
- A denial with `reason: "rule"` and `action: "deny"` matched an explicit deny;
  check the `rule` field.
- DNS resolution is not filtered by policy. A guest can resolve a name, but
  the connection is allowed only if the resolved destination IP, port and
  protocol match the policy rules.

Logs never include payloads, HTTP headers or bodies, URL paths or query
strings, DNS names, environment values, or secrets. A run's log is rotated with
a `.1` backup when it reaches 16 MiB. Log files are created with mode `0600`.

## Interactions

- **Warm pools and snapshots:** policy snapshots are stored with the run. The
  supported cells currently do not use warm pools for policy runs (`--policy`
  or an active image default policy cannot be combined with `--pool` or
  `paca pool fill`); snapshots reject policy runs where their network mode is
  fixed to `none` (including Windows HCS snapshots).
- **`--network none`:** still the only truly networkless mode. Policy never
  creates a network device and is never a substitute for VM isolation.
- **Windows guest logging:** Windows guest policy runs are enforced by HCN
  endpoint ACLs and record only `policy.load` in `network.jsonl`; per-flow
  `tcp.connect` and `udp.flow` decision logs are available on the netstack
  cells (Linux KVM/VZ, Linux HCS, and macOS VZ guests).
- **Host-side gateways and MCP:** out of scope for Paca. The policy model covers
  guest egress only.

## Security notes

- Enforcement happens on the host: the host gateway process on netstack cells
  and host-side HCN endpoint ACLs on Windows guests; the guest is not trusted
  to configure or obey policy.
- Matching is on destination IP, port and protocol. There is no hostname or
  payload inspection, and DNS resolution is not an enforcement boundary.
- The policy snapshot and log are host files with mode `0600`. Guest read
  access to the host filesystem would bypass the intended boundary, so do not
  share the run directory with the guest.
