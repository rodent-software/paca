---
title: "Rename Scripts to scripts"
state: merged
author: keenan
base: main
head: de8864ddaac7120b2026ff2bc7b68c5d7ccd303c
head_ref: lowercase-scripts
created: 2026-12-07T03:10:26Z
merged_base: abd5eb97158807743b1313dad379d81dd9979efc
merged_head: 66770e9381d7815caab824c6e6d75e1ca04ac633
merged_by: keenan
merged_at: 2026-12-07T03:10:53Z
---
Rename the top-level `Scripts` directory to `scripts`.

- Move every shell script to `scripts/`.
- Update README, docs, code error messages, `.gitignore`, `bench/pool` and
  script-to-script references.
- Historical spike docs also use the lowercase path.

`go test ./...`, `go vet ./...` and shell syntax checks pass.
