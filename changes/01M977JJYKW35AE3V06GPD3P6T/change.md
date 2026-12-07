---
title: "Replace the example directory with real Pacafile tests"
state: open
author: keenan
base: main
head: abd5eb97158807743b1313dad379d81dd9979efc
head_ref: release-examples
created: 2026-12-07T03:08:21Z
---
Replace the leftover example directories with tests and a real workflow fixture.

- Remove `Examples/pacafiles`: the Linux and macOS definitions are now inline
  test fixtures in `internal/pacafile/example_test.go`, with real `ExampleParse`
  and `ExampleResolve` functions.
- Keep a user-facing Linux example directly in `docs/pacafile.md`.
- Remove `Examples/runc-caller`; the runc-compatible surface remains documented
  and tested by the runtime, but the unrelated script is gone.
- Move the Xcode workflow fixture from `Examples/macos-xcode` to
  `testdata/macos-xcode` and update the Paca workflow and docs.

`go test ./...`, `go vet ./...` and shell syntax checks pass.
