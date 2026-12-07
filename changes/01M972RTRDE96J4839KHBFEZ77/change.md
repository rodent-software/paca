---
title: "Add the Git metadata transport for the Vole store"
state: merged
author: keenan
base: main
head: f32d5331922880c1aa34bd7756184875f9be90bb
head_ref: issue/71-vole-git
created: 2026-12-07T01:44:23Z
merged_base: 2ec1afb66c602f451a4c8ffcbd61e47a47a72c15
merged_head: f32d5331922880c1aa34bd7756184875f9be90bb
merged_by: keenan
merged_at: 2026-12-07T01:46:10Z
---
Third slice for #71.

Landed:

- `GitRepository`, the live metadata transport behind the repository seam.
- Lazy local working cache; no network work in the constructor.
- Fetch/checkout/reset of the configured metadata branch.
- `ReadFile` via `git cat-file` / `git show`.
- `WriteFiles` applies files/removals, commits with a fixed Paca identity and
  pushes `HEAD:refs/heads/<branch>`.
- First-writer orphan-branch initialization for a repo whose metadata branch
  does not exist yet.
- Blob operations still delegate to `artifact.BlobStore`.
- Tests run the full Store conformance suite against a local bare Git remote,
  verify metadata persistence from a second cache and cover a missing file.

Still next:

- Vole SSH LFS blob transport
- optimistic retry for concurrent metadata writes
- CLI `image push` / remote `image pull`

This PR does not claim live Vole integration end to end yet; the local bare Git
remote exercises the same Git operations Vole exposes over SSH.
