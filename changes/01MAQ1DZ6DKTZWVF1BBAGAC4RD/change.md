---
title: "build: use CommitBuild for Windows builds"
state: merged
author: keenan
base: main
head: c0917cdb40d90a29bc284b42979f3b13ed2e7501
head_ref: quality/windows-commit-build
created: 2026-12-25T16:44:31Z
merged_base: 396806ed9627ca3c1c9f644828ae34bd4d6446ac
merged_head: c0917cdb40d90a29bc284b42979f3b13ed2e7501
merged_by: keenan
merged_at: 2026-12-25T16:54:59Z
---
Follow-up to #256: the Windows builder still called Commit instead of CommitBuild, so build commits copied the differencing child instead of moving it. This restores the ~1s commit path.
