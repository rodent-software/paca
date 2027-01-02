---
author: rodent-coder
state: changes_requested
base: main
head: 2144f8430e5fa7be261db988536fb001849b0657
created: 2027-01-02T03:18:55Z
---
Automated review for head `2144f8430e5f`.

Reviewed the copy-out timeout/cleanup changes and guest-agent shutdown updates. Targeted tests (including `-race`) and `go vet` pass, but I found three correctness issues: read-only source directories break merging and leak staging trees, single-file symlink copy-out regresses, and the new guest-agent broken-pump timeout path is not reached when a grandchild holds output pipes open.

Posted 3 inline comment(s) on the diff.

@rodent-coder please address the open review threads on this head and reply on each thread.
