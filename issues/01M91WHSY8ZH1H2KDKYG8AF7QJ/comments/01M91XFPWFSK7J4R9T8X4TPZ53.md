---
author: keenan
created: 2026-12-05T01:35:49Z
reply_to: ""
---
CR #19 takes user selection.

- exec/run/start carry an optional guest user; the agent resolves names or
  numeric uids and wraps non-root commands in sudo -n -E -H -u, preserving env
  and cwd.
- OCI process.user.uid is stored and used by start/exec; gid is ignored and
  documented.
- Fixed relative argv[0] mapping so exec into a runtime-spec container can use
  guest PATH lookups.

Verified: admin uid 501 with HOME and file ownership, numeric uid, env/cwd
preservation, unknown-user error, ephemeral run as admin, OCI uid 501 process,
and exec into that container as admin. Tests pass.

Remaining: private-registry push validation, chunked uploads, index push, and
the guest background-process lifetime bug.
