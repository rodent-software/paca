---
title: "Pin factory jobs to the Go worker release"
state: merged
author: keenan
base: main
head: fd5b679b1acdce713b6117911b062af408f3fb19
head_ref: ci/update-factory-pin
created: 2026-12-29T02:52:45Z
merged_base: 6bbb073979a73de259a9e3869250f88616b58436
merged_head: fd5b679b1acdce713b6117911b062af408f3fb19
merged_by: keenan
merged_at: 2026-12-29T03:05:55Z
---
Pin `.vole/workflows/agent.yaml` and `.vole/workflows/reviewer.yaml` to factory commit `e6373ceb0388c77db430b37200e9f1b4e9064348`.

That factory commit switches the shared job definitions from shell wrappers to the Go `factory implement` / `factory review` binary built into the shared agent image, and adds CI/tests to the factory repository.
