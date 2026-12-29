---
title: "Run integration tests with higher explicit parallelism"
state: merged
author: keenan
base: main
head: 3bb6de4e57622b8e554b1bd23fa2b175bc25563a
head_ref: ci/test-parallelism
created: 2026-12-29T20:15:26Z
merged_base: 4eb9a8c2fd9b44be6a4653e5513241006dbf0831
merged_head: 3bb6de4e57622b8e554b1bd23fa2b175bc25563a
merged_by: keenan
merged_at: 2026-12-29T20:43:30Z
---
Increase integration test parallelism in the verify workflow.

- Add `-parallel 8` to the Linux race, Linux arm64, and macOS test steps, keeping the default package concurrency.
- Go defaults `-parallel` to `GOMAXPROCS`; on small guests that underuses the mostly-subprocess-waiting integration tests.
- 16 concurrent tests caused the existing 10s run-wait deadline to fail under contention; 8 is a safe moderate limit.
