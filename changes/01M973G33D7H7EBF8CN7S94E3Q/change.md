---
title: "Add the Git LFS SSH blob transport"
state: merged
author: keenan
base: main
head: 4859345beb6d501ebef7832ccea7bff08786e18e
head_ref: issue/71-lfs-transport
created: 2026-12-07T01:57:05Z
merged_base: 8e128b45089d4e7fbb729e00ce568f13afa992b7
merged_head: 4859345beb6d501ebef7832ccea7bff08786e18e
merged_by: keenan
merged_at: 2026-12-07T02:03:34Z
---
Fourth slice for #71.

Landed:

- `LFSClient`, an `artifact.BlobStore` over the pure-SSH
  `git-lfs-transfer` protocol.
- Pkt-line framing and status/payload handling.
- SSH remote parsing for `ssh://` and scp-like URLs.
- Host-key policy: strict by default, `PACA_KNOWN_HOSTS`, and explicit
  `PACA_INSECURE_HOST_KEY=1` to disable checking.
- SSH command selection from `PACA_SSH_COMMAND` or `GIT_SSH_COMMAND`.
- `Stat` via the batch answer.
- `Put` with noop detection, size verification, upload and verify.
- `Open` range reads via a temporary file, since the SSH transfer protocol has
  no range request.
- Tests drive the client against a protocol fixture and run the full Store
  conformance suite through `GitRepository` + `LFSClient`.

Not in this slice:

- CLI `image push` / remote `image pull`
- optimistic retry for concurrent metadata writes
- a live Vole integration test

The next slice wires the transport into the CLI.
