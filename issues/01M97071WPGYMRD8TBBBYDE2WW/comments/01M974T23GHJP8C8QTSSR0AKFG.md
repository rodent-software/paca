---
author: keenan
created: 2026-12-07T02:20:01Z
reply_to: ""
---
Final slice is up as change request #83 and closes this issue on merge:

- branch: `issue/71-finish`
- head: `1ebd5bf`
- https://rodent.software/paca/changes/01M974STJG4FBP5BPP21WYMBFR

It adds optimistic retry for concurrent metadata pushes and `paca build --push`.
Metadata conflicts now reread the index, merge the update, and retry with
bounded backoff; a test proves a concurrent image tag survives. `build --push`
saves locally, pushes the same output to the configured Git + LFS remote, and
records the user-facing output reference.

This completes the store/distribution scope. Vole's executor still needs to call
remote `image:` resolution; that is integration outside this issue.
