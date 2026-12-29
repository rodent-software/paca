---
title: "Run integration tests with higher explicit parallelism"
state: open
author: keenan
base: main
head: f083d7839157c4ed7e4d2e21273420d8c23c8d68
head_ref: ci/test-parallelism
created: 2026-12-29T20:15:26Z
---
Increase test parallelism in the verify workflow.

- Add `-p 8 -parallel 16` to the Linux race, Linux arm64, and macOS test steps.
- Go defaults both limits to `GOMAXPROCS`; on small guests that underuses the mostly-subprocess-waiting integration tests.
- No test coverage or behavior change; only scheduling limits.
