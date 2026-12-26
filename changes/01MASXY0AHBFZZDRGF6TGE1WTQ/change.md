---
title: "test: cover CLI, guest copy, runtime, build, and schema helpers"
state: open
author: keenan
base: main
head: 122f691398d8ee061db9c157f1adf4d310c65a24
head_ref: quality/coverage-round3
created: 2026-12-26T19:41:06Z
---
Raise statement coverage from 59.4% to 65.7% and raise the verify floor from 59.0% to 65.0%.

- Add a testable process-exit seam in `cmd/paca` and cover command dispatch, session/list/gc/stop/rm/ip/network log, exec/cp/image/asset/vmhost validation, and create/init/bootstrap argument handling.
- Exercise `copyInLinuxGuest`/`copyOutLinuxGuest` against a fake guest control socket, plus runtime `Exec`/`NetworkLogPath`/`List`/`GC`/scratch disk/asset resolution, guest validation, secret helpers, and guest network close.
- Cover build lock prebuild/policy checks and scratch base import/error paths; add image inspection/publish, asset metadata, and Pacafile validation/helper cases.
- Keep the new fixtures portable to macOS and Windows.
