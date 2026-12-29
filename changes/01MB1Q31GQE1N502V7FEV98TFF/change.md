---
title: "Run integration tests with higher explicit parallelism"
state: open
author: keenan
base: main
head: 3bb6de4e57622b8e554b1bd23fa2b175bc25563a
head_ref: ci/test-parallelism
created: 2026-12-29T20:15:26Z
---
Increase integration test parallelism in the verify workflow.

- Add `-parallel 8` to the Linux race, Linux arm64, and macOS test steps, keeping the default package concurrency.
- Go defaults `-parallel` to `GOMAXPROCS`; on small guests that underuses the mostly-subprocess-waiting integration tests.
- 16 concurrent tests caused the existing 10s run-wait deadline to fail under contention; 8 is a safe moderate limit.
