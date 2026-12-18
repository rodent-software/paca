# Egress network policy

`--network nat` alone gives a guest unrestricted outbound access to anything the
host can route. Add `--policy` to run the guest behind a host-enforced egress
gateway instead:

```sh
paca run paca-quickstart --network nat --policy locked-down -- /bin/busybox true
```

Policy runs are opt-in. Omitting `--policy` keeps the existing `--network nat`
behaviour. `--network none` remains the only no-network mode; it has no
interface for a policy to control, and combining it with `--policy` is an
error.

Policy is an egress control, not a substitute for VM isolation. It does not
restrict `--share`, `--publish`, or the guest's ability to run code.

## Supported cells

Host-enforced policy runs are currently supported for Linux guests on Linux KVM
and for Linux guests on macOS VZ. Other cells reject `--policy` with a clear
error rather than running without enforcement:

- Windows guests and Linux guests on Windows HCS
- macOS guests on Apple Virtualization.framework
- Pacafile builds and snapshot restores that do not support the option

## Policy files

A policy is YAML (JSON is also accepted because it is valid YAML). Policies are
compiled on the host before boot. Version 1 looks like this:

```yaml
version: 1
default: deny
rules:
  - id: example-https
    action: allow
    domain: example.com
    ports: [443]
    protocols: [tcp]
  - id: example-subdomains
    action: allow
    domain: "*.example.com"
    ports: [443]
    protocols: [tcp]
  - id: internal-mirror
    action: allow
    ip: 10.20.0.0/16
    ports: [443, 80]
    protocols: [tcp]
  - id: block-telemetry
    action: deny
    domain: "*.telemetry.example.com"
    ports: [443]
    protocols: [tcp, udp]
  - id: local-service
    action: allow
    host_loopback: true
    ports: [11434]
    protocols: [tcp]
```

Rules:

- `version` must be `1` (omitted means `1`).
- `default` is `allow` or `deny` and applies when no rule matches.
- `action` is `allow` or `deny`.
- Every rule has exactly one selector:
  - `domain`: an exact name or a single leading `*.` wildcard. A wildcard
    matches subdomains, not the bare domain.
  - `ip`: a literal IPv4/IPv6 address or a CIDR prefix. A literal is treated as
    `/32` or `/128`. `0.0.0.0`, `::`, and wildcard prefixes are rejected; use
    `default` for an all-destinations decision.
  - `host_loopback: true`: Paca's virtual host-loopback forward. It is not
    guest loopback and not a literal address, so it does not depend on a
    backend gateway IP.
- `ports` is required: a port, a range such as `8000-8100`, or a YAML list.
- `protocols` is required: one or both of `tcp`, `udp`.
- `id` is optional but must be unique within one policy file. It is recorded in
  the decision log.

Explicit `deny` always wins over `allow`, in the same file or in any layer. For
a normal destination, every layer must allow the connection: a layer with
`default: deny` only permits destinations matched by one of its allow rules.
This means an administrator's default-deny cannot be widened by a project file,
kit, or CLI flag. Host loopback is stricter: it is never allowed implicitly,
even under `open`; it requires an explicit `host_loopback: true` allow rule and
is still subject to any deny rule.

Hostname rules are enforced through Paca's host DNS interceptor. The guest's
DNS query is checked before it is forwarded, and answers are attributed to the
name for that run so the later TCP/UDP connection can be matched. A connection
to a literal IP that was not resolved through the interceptor matches only
`ip` rules. Paca does not decrypt TLS or inspect HTTP request paths or headers;
an explicit deny domain also blocks resolution of that name. For services on a
shared CDN address, add explicit deny rules for names that must never be
reached.

## Presets

Pass a preset name instead of a file path. Presets are versioned built-in
policies:

- `locked-down`: default deny with no external allow rules. Internal
  DHCP/DNS gateway plumbing still works, but the guest cannot reach any
  external destination or host loopback service until a policy adds an allow.
- `balanced`: default deny plus allow rules for common development endpoints
  over HTTPS (GitHub and raw content, PyPI, npm, Go proxy and checksum,
  crates.io, Debian/Ubuntu and Alpine package mirrors), plus HTTP/HTTPS for
  package mirrors.
- `open`: default allow with no implicit denies. It still does not allow host
  loopback implicitly and keeps the full decision log.

Repeat `--policy` to layer sources; order records the layers, but the merge is
monotonic (explicit deny wins and every layer must allow):

```sh
paca run paca-quickstart --network nat \
  --policy locked-down --policy ./allow-forge.yaml -- /bin/busybox true
```

The effective policy is written to `network-policy.json` in the run directory
with a SHA-256 digest. A named run's daemon reloads that snapshot, so later
edits to the source files do not change a running run.

## Host loopback, publish, and shares

On KVM and macOS VZ, the virtual address `192.168.127.254` forwards to host
loopback (`127.0.0.1`). In a policy run that shortcut is denied unless the
policy has an explicit `host_loopback: true` rule for the port. The internal
gateway, DNS proxy, and proxy listeners remain reachable for boot and policy
enforcement; they are not arbitrary host services.

`--publish <host-port>:<guest-port>` is host-to-guest ingress and is unaffected
by egress policy. It still listens only on host loopback. `--share` is a
filesystem transport outside the network policy boundary; use read-only or
workspace controls when sharing with untrusted agents.

## Inspect decisions and diagnose blocks

Each policy run appends JSON Lines to `network.jsonl`:

```json
{"v":1,"ts":"2026-12-18T17:30:12.123Z","run":"job-1","event":"tcp.connect","action":"deny","proto":"tcp","dst":"api.example.com","dst_ip":"203.0.113.10","port":443,"reason":"default","policy":"sha256:..."}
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
- `event`: `policy.load`, `dns.query`, `tcp.connect`, `udp.flow`, or an error
- `dst` / `dst_ip` / `port` / `proto`: destination metadata
- `reason`: `rule`, `default`, or `host-loopback`
- `rule` and `layer`: the matched rule id and policy source
- `policy`: the effective policy digest

Common blocks:

- A DNS query denied with `reason: "default"` means the name was never resolved.
  Add an allow rule for the domain (or use `open` for a migration test).
- A TCP denial with `reason: "rule"` and `action: "deny"` matched an explicit
  deny; check the `rule` field.
- A denied connection with no `dst` name means the guest connected to a literal
  IP. Add an `ip` rule or make the client use DNS.
- A blocked host-loopback connection has `reason: "host-loopback"`; add an
  explicit `host_loopback: true` allow for that port.

Logs never include payloads, HTTP headers or bodies, URL paths or query
strings, DNS response bodies, environment values, or secrets. A run's log is
rotated with a `.1` backup when it reaches 16 MiB. Log files are created with
mode `0600`.

## Interactions

- **Warm pools and snapshots:** policy snapshots are stored with the run. The
  supported Linux KVM/VZ cells currently do not use warm pools for these runs;
  snapshots reject policy runs where their network mode is fixed to `none`.
- **`--network none`:** still the only truly networkless mode. Policy never
  creates a network device and is never a substitute for VM isolation.
- **Host-side gateways and MCP:** out of scope for Paca. The policy model covers
  guest egress and explicit host-loopback access only.

## Security notes

- Enforcement and logging happen in the host gateway process; the guest is not
  trusted to configure or obey policy.
- Domain rules rely on the host DNS interceptor and per-run attribution. A
  guest that connects directly to an IP is matched by `ip` rules, not by domain
  rules.
- The policy snapshot and log are host files with mode `0600`. Guest read
  access to the host filesystem would bypass the intended boundary, so do not
  share the run directory with the guest.
