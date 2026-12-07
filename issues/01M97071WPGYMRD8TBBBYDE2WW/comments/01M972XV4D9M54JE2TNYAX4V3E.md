---
author: keenan
created: 2026-12-07T01:47:07Z
reply_to: ""
---
Naming decision: the store is a **Git + LFS artifact store**, not a
Vole-specific store. Vole is the first supported hosting backend/profile.

Generic:
- Paca metadata branch layout (`index.json`, `manifests/...`, LFS pointer files)
- Git metadata read/write
- content-addressed blob upload/download
- repository-scoped Store + reference-prefix resolver

Vole/host-specific:
- mapping `paca://host/...` names to concrete Git repositories
- repository provisioning and ACLs
- SSH key/auth setup
- LFS transfer mode: Vole's pure-SSH `git-lfs-transfer` is not universal
- quotas, GC policy and admin operations

Recommended code naming before the LFS transport lands:
- rename `internal/artifact/vole` to `internal/artifact/gitlfs`
- use `GitLFSStore`/`GitLFSRepository` rather than `VoleStore`
- put Vole-specific remote/repo/auth mapping in a host profile outside the
  artifact package

Do not claim GitHub/GitLab compatibility until a host's LFS transport and auth
are tested. Documentation should say “Paca distributes artifacts through Git +
LFS; Vole is the first supported host.”
