---
title: "Migrate shared jobs to lemming"
state: merged
author: keenan
base: main
head: c4d0d2e0e731b073a1b7ccf6ae23ece67c182484
head_ref: ci/migrate-lemming
created: 2026-12-29T16:19:11Z
merged_base: fd5b679b1acdce713b6117911b062af408f3fb19
merged_head: c4d0d2e0e731b073a1b7ccf6ae23ece67c182484
merged_by: keenan
merged_at: 2026-12-29T16:31:14Z
---
Migrate the shared agent and reviewer workflows to the renamed **lemming** repository.

- Update `uses:` references from `factory/.vole/jobs/...` to `lemming/.vole/jobs/...` pinned at `8526ecb7175669ee3d6b5ba6e697e821cf7c16c3`.
- Update workflow comments and AGENTS guidance from the old factory wording to lemming agent orchestration and shared job definitions.
- The job definitions now run `lemming implement` / `lemming review` from the Go binary built into the worker image.
