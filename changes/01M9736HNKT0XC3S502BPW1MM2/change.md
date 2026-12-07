---
title: "Name the remote store Git LFS rather than Vole"
state: merged
author: keenan
base: main
head: 8e128b45089d4e7fbb729e00ce568f13afa992b7
head_ref: issue/71-gitlfs-rename
created: 2026-12-07T01:51:53Z
merged_base: f32d5331922880c1aa34bd7756184875f9be90bb
merged_head: 8e128b45089d4e7fbb729e00ce568f13afa992b7
merged_by: keenan
merged_at: 2026-12-07T01:53:12Z
---
Resolve the Vole-specific naming now.

- Rename `internal/artifact/vole` to `internal/artifact/gitlfs`.
- Rename `RepoStore` to `gitlfs.Store`.
- Keep `GitRepository` as the Git metadata transport.
- Update docs/README to say Paca distributes artifacts through Git + LFS, with
  Vole as the first supported host.
- Issue #71 is retitled and rewritten around the generic Git + LFS store.

No behavior changes. The host profile remains responsible for repository
mapping, auth, ACLs, provisioning and quotas. GitHub/GitLab compatibility is not
claimed until their LFS transports are tested.
