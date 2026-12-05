---
title: "R3: deterministic guest networking and port publishing"
state: merged
author: keenan
base: main
head: 6dd04041bb2e41015e85f1124fccf69b2af25050
head_ref: oci/r3-net
created: 2026-12-05T00:36:52Z
merged_base: 850c74eb80d5b5dadbd227e05c02da7470209ecf
merged_head: 6dd04041bb2e41015e85f1124fccf69b2af25050
merged_by: keenan
merged_at: 2026-12-05T00:42:37Z
---
R3 networking, second half: a run now has a deterministic address and
`--publish` puts a guest TCP service on the host's loopback.

What changed:
- **Deterministic address**: every run gets a stable `192.168.64.200-250`
  address derived from its name. The VM host assigns it over the agent and
  stores it in `run.json`; `paca ip` and `paca ps` show it.
- **No dependence on vmnet DHCP** for host-to-guest traffic. The guest-side
  script re-applies the address until en0 keeps it through configd startup, and
  leaves DHCP alone so DNS/configd still work when a lease arrives.
- **`paca create --publish <host>:<guest>`**: a loopback TCP proxy resolves the
  guest address per connection, so it works even if the address was assigned
  after the listener started. Invalid or busy mappings come back as warnings
  from `create`; the run still starts.
- Control protocol gained `.network`/`NetworkMessage` (one request per control
  connection, so `create` opens a second connection for it).
- Agent connections now close VZ's socket after duplicating its fd (same
  pattern as tart), which removes the descriptor-ownership race that made
  reused/extra connections unreliable.

Evidence on `tahoe-base` (macOS 26 guest):
- Two concurrent guests (`rt38`, `rt39`), addresses `192.168.64.219` and
  `192.168.64.242`.
- `python3 -m http.server 8000` in each; `curl 127.0.0.1:18000/` and
  `:18001/` both returned 200 while both guests were live. The guest's own
  log shows the requests arriving from 192.168.64.1.
- Guest outbound HTTPS (`https://example.com`) returned 200 and DNS resolved
  once DHCP supplied the network service.
- A second create on an already-published host port prints
  `warning: could not publish 18003:8000: ... Address already in use` and still
  creates the run.
- `paca cp` and `paca exec` still pass their previous checks; `swift test`
  passes (static address determinism/range, `.network` frame, message
  round-trip).

Not done: opt-in live directory shares (virtiofs). That is the remaining R3
item; it needs a VZ shared-directory device at boot plus a guest mount, and is
separate from the network path.

One caveat worth stating: image preparation still boots over DHCP/SSH because
the agent is what preparation installs. On a cold boot where DHCP never answers,
preparation can still fail after its retry. Run networking no longer has that
dependency.
