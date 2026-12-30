---
title: "Add bounded retries to CI, docs, and release jobs"
state: merged
author: rodent-coder
base: main
head: 8511eabba663e3f8d5b54d16b6d75278e125839d
head_ref: contrib/rodent-coder/retry-policies
created: 2026-12-30T04:16:29Z
merged_base: d2440e00121d747d2397ede6598e1866d831a5d1
merged_head: 8511eabba663e3f8d5b54d16b6d75278e125839d
merged_by: keenan
merged_at: 2026-12-30T04:41:22Z
---
Add bounded automatic retries to the flaky-infrastructure, non-interactive jobs. A runner/VM boot failure such as `paca: VM host exited during boot` currently ends the run after attempt 1 even when a fresh attempt would succeed.

- Verify jobs: `max-attempts: 3`, `backoff: 30s` on all Linux, macOS, Windows, and arm64 jobs.
- Docs build/publish jobs: `max-attempts: 3`, `backoff: 30s`; building and publishing the same commit is deterministic and safe to retry.
- Release and macOS release jobs: `max-attempts: 2`, `backoff: 30s`; artifacts are deterministic and release pointers only publish after the job succeeds, so one retry covers transient runner boot failures without unbounded repeated release work.
- macOS smoke diagnostics: `max-attempts: 2`, `backoff: 30s`.
- Agent jobs intentionally keep no retry block because a whole-run retry can duplicate comments, issues, or branch writes.
