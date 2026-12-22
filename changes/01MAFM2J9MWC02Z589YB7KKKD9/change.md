---
title: "Update Paca docs and release workflow for v0.2.0"
state: merged
author: keenan
base: main
head: 468494bb12a9096e11bf468bfdb2273413626dfc
head_ref: release/v0.2.0-docs
created: 2026-12-22T19:36:25Z
merged_base: 4b72285ba8e398c45a7411ec74abe21004faf241
merged_head: 468494bb12a9096e11bf468bfdb2273413626dfc
merged_by: keenan
merged_at: 2026-12-22T19:36:36Z
---
Point the direct-download example at v0.2.0, document Homebrew on both Apple silicon and Intel, refresh the release guide examples, and create /dev/fd in the package-repository step so repo-add process substitution works in minimal Paca guests.
