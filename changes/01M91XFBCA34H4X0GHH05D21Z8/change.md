---
title: "Guest user selection for exec, run and OCI processes"
state: merged
author: keenan
base: main
head: 671e7bb7356df0bfd5ff80043ba93442848456de
head_ref: polish/user-selection
created: 2026-12-05T01:35:37Z
merged_base: 1986f256f6a7f5227d7710677cbaa78f48e3802d
merged_head: 671e7bb7356df0bfd5ff80043ba93442848456de
merged_by: keenan
merged_at: 2026-12-05T01:40:04Z
---
User selection from #16: commands can now run as a guest account instead of
always root.

- `ExecRequest`/`StartMessage` gained an optional `user`. The agent resolves a
  name or numeric uid (`getpwnam_r`/`getpwuid_r`) and wraps non-root commands as
  `sudo -n -E -H -u <name>`. `-E` keeps the request environment, `-H` derives
  HOME from the account; cwd is preserved by the spawn.
- **`paca exec --user <name|uid>`** works for image runs and runtime-spec
  containers. **`paca run --user`** now means the guest user on prepared images
  and still means the SSH login user on unprepared images.
- **OCI** `process.user.uid` is stored in run.json and used by `start`; `exec
  --process` honours it too, with an explicit `--user` taking precedence. `gid`
  is ignored (documented in docs/oci-contract.md), because the agent is root.
- Fixed a related mapping bug: relative `argv[0]` is no longer rewritten into
  the shared rootfs, so `paca exec <oci> -- sh` resolves through the guest PATH
  instead of `/Volumes/paca/rootfs/sh`.

**Verified** on tahoe-base:
- `--user admin` → uid 501, HOME=/Users/admin, file created owned by admin.
- `--user 501` resolves to admin; `--user nosuch` fails with "no guest user".
- `--env FOO=bar --cwd /Users/admin` survive the sudo wrapper.
- `paca run tahoe-base --user admin -- id -u` → 501.
- OCI bundle with `process.user.uid=501` writes `owner.txt` containing 501;
  `paca exec --user admin` into that container reads it as admin.
- `swift test` passes (new protocol/path tests).

Remaining in #16: private-registry push validation, chunked uploads, index
push, and the guest background-process lifetime bug.
