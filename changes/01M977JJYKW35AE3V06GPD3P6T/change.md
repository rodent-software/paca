---
title: "Replace the example directory with real Pacafile tests"
state: merged
author: keenan
base: main
head: abd5eb97158807743b1313dad379d81dd9979efc
head_ref: release-examples
created: 2026-12-07T03:08:21Z
merged_base: 213303181c53bd0f46f527d0440e67f33218046e
merged_head: abd5eb97158807743b1313dad379d81dd9979efc
merged_by: keenan
merged_at: 2026-12-07T03:09:15Z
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
