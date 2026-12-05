---
author: keenan
created: 2026-12-05T02:07:55Z
reply_to: ""
---
Rebased onto main (which now includes #22's chunked uploads) and resolved the
conflicts:

- README combines the chunked-upload description with the single-manifest note.
- r5-roundtrip.py keeps both `--chunked` and `--target`; --target setup sits
  after the build check, chunked stays in the registry setup.

Re-verified after the rebase: default PASS, --chunked PASS (61 PATCHes),
--target ttl.sh PASS. Merge is now clean.
