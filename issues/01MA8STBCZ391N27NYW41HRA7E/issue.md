---
title: "Pacafile UX: resolve paths from the Pacafile directory and focus context hashing"
state: closed
author: keenan
created: 2026-12-20T04:02:06Z
---
Relative Pacafile paths and build-context hashing are surprising:

- `context`, `copy.from`, and relative `image.policy` paths resolve against the caller's working directory, not the Pacafile's directory, so `paca build -f path/to/Pacafile` behaves differently from running inside that directory.
- The context digest hashes the entire context tree except the lockfile, including `.git`, dependency directories, and unrelated files. That slows builds and produces noisy lockfile context digests.

Acceptance criteria:
- Paths load relative to the Pacafile file's directory (with the current directory as the fallback for in-memory parsed files), and resolved paths are visible in plan/check output.
- The context digest covers only inputs that can affect the build: referenced relative copy sources and relative policy files (still excluding the lockfile).
- Docs and tests cover invocation from outside the Pacafile directory and unrelated-file stability.
