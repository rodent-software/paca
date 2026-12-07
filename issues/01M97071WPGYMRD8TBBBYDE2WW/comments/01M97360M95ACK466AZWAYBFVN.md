---
author: keenan
created: 2026-12-07T01:51:35Z
reply_to: ""
---
Naming is resolved and applied.

- `internal/artifact/vole` is now `internal/artifact/gitlfs`.
- `RepoStore` is `gitlfs.Store`; `GitRepository` remains the Git metadata
  transport.
- Docs now say Paca distributes artifacts through Git + LFS, with Vole as the
  first supported host.
- The issue title and body now describe the generic Git + LFS store; Vole is a
  host profile for repository mapping, auth, ACLs, quotas and provisioning.

Do not claim GitHub/GitLab compatibility until their LFS transports and auth
have been tested.
