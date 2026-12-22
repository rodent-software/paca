---
title: "Keep text files LF in every checkout"
state: merged
author: keenan
base: main
head: 0e618862fc1ffccf2394ff2120159954b8732f55
head_ref: ci/gitattributes
created: 2026-12-22T21:17:03Z
merged_base: 6e4fe627c470df75e264b763218398622670cf58
merged_head: 0e618862fc1ffccf2394ff2120159954b8732f55
merged_by: keenan
merged_at: 2026-12-22T21:27:53Z
---
Windows checkouts default to CRLF with core.autocrlf=true, which made CI's gofmt step report every Go file as unformatted and can break POSIX scripts. Add .gitattributes so text files check out with LF on every platform and declare binary assets explicitly.
