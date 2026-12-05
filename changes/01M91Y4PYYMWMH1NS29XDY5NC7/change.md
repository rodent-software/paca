---
title: "runc compatibility: --root, list --format json and global flags"
state: merged
author: keenan
base: main
head: faf8ce6821f37b4f2815febb325fabb5b3b99da4
head_ref: polish/runtime-compat
created: 2026-12-05T01:47:17Z
merged_base: 6e96661617b6d12267f6881c06ee4709844c9132
merged_head: faf8ce6821f37b4f2815febb325fabb5b3b99da4
merged_by: keenan
merged_at: 2026-12-05T01:52:56Z
---
The OCI surface was usable but not quite runc-shaped: no `--root`, no `list`,
and a `--debug` flag would have been misparsed. This closes that gap.

- **`--root <dir>`** now relocates run state to `<dir>/runs`. Images and the
  content store stay in Paca's home (`PACA_HOME` or `--home`), because they are
  shared artifacts rather than per-container state. Every runtime verb honours
  it: create, start, state, exec, kill, delete, ps/list, gc, rm, stop, cp, ip.
  `SessionCreate` takes an optional runs root, and `RunState.find`/`list` take
  an optional root.
- **`paca list`** prints a runc-like table (ID PID STATUS BUNDLE CREATED).
  `--format json` works for both `list` and `ps` and emits
  `{id,pid,status,bundle,created}` rows; status maps to running/created/stopped.
- **`--debug`** is parsed as a boolean and ignored, so runc-style callers do not
  have it consume the next argument.
- Documented in docs/oci-contract.md and covered by the Python caller, which now
  creates/lists/deletes a container under a temporary `--root` and verifies the
  default home has no runs.

Verified:
- `paca --root /tmp/pacaroot create --bundle ...` booted with 0 entries in the
  default home; start/state/exec/delete worked; `list --format json` reported
  the container; deleting left `--root/runs` empty.
- `swift test` passes, including a new test for separate runs roots.
- `Examples/oci-caller/paca-smoke.py` passes end to end.

This is compatibility polish, not a new milestone. Remaining in #16 is
distribution work that needs external credentials/services (private-registry
push validation, chunked uploads, index push).
