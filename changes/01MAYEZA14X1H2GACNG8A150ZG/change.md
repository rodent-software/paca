---
title: "Reviewer posts validated inline comments"
state: merged
author: keenan
base: main
head: 8876f4bffaadc8ecd42b4c320913921d242a28d7
head_ref: fix/reviewer-inline-comments
created: 2026-12-28T13:55:52Z
merged_base: 6b00cc049953e6404565ae0bb90838fe597fa549
merged_head: 8876f4bffaadc8ecd42b4c320913921d242a28d7
merged_by: keenan
merged_at: 2026-12-28T14:07:31Z
---
The reviewer previously posted one flat summary comment because `.vole/agents/review.sh` captured Pi's prose verbatim and called `vole change comment` without an anchor.

This changes the reviewer wrapper to post wrapper-validated inline review comments:

- Ask Pi for one JSON object with a `summary` and a list of `comments` carrying `path`, `line`, `side`, `severity`, and `body`.
- Parse the response defensively (raw JSON, fenced JSON, or an embedded JSON object).
- Validate every finding before any forge write: relative forward-slash path, positive integer line, `new`/`old` side, non-empty body and severity, and path/line existence against the relevant reviewed commit (`head` for `new`, merge-base for `old`). Reject binary files, path traversal, and overlong bodies.
- Post each finding with `vole change comment <id> -F <file> --path <path> --line <line> --side <side>`, prefixed with the reviewed head and severity.
- Post a summary comment afterward, noting how many inline comments were posted.
- Keep the model itself read-only; the wrapper remains the only forge writer.

Validated with a mock harness: valid new/old anchored comments, fenced JSON extraction, empty comments, and rejection of malformed JSON, out-of-range lines, missing old-side paths, and traversal paths before any comment call.
