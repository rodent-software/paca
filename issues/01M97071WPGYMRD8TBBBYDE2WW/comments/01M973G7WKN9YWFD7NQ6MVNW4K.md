---
author: keenan
created: 2026-12-07T01:57:10Z
reply_to: ""
---
Fourth slice is up as change request #80:

- branch: `issue/71-lfs-transport`
- head: `4859345`
- https://rodent.software/paca/changes/01M973D9Z8T3G0C6J7B7Q4Q4XW

It adds `LFSClient` over pure-SSH `git-lfs-transfer`: pkt-line framing, SSH
remote parsing, strict host-key policy by default, `Stat`, `Put`, and ranged
`Open` via a temporary file. Tests drive the protocol against a fixture and run
the full Store conformance suite through `GitRepository` + `LFSClient`.

Still next: CLI push/pull wiring, optimistic metadata retry, and a live Vole
integration test.
