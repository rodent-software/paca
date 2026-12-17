---
title: "Reorganize documentation for onboarding"
state: merged
author: keenan
base: main
head: b1df5438d8069c6ebb4887fac8468824b74179be
head_ref: docs-onboarding-flow
created: 2026-12-17T19:04:01Z
merged_base: ec4fc6f01aeb5c4d11379bbcadbdd9ec813cb175
merged_head: b1df5438d8069c6ebb4887fac8468824b74179be
merged_by: keenan
merged_at: 2026-12-17T19:10:47Z
---
## Summary

- reorganize the documentation around installation, a first successful run, VM workflows, image workflows, and reference material
- add task-oriented guides and a CLI reference while simplifying the overview and README
- streamline the Windows install and Alpine quickstart commands, and connect guides with clear next steps

## Validation

- documentation link and fragment checks pass with no warnings
- repository link checker passes
- strict MkDocs build passes
- Linux/amd64 quickstart and Pacafile tutorial pass end to end in a temporary environment
