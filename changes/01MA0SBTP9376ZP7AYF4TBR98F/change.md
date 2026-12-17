---
title: "scripts: publish Xcode images through the artifact store"
state: open
author: keenan
base: main
head: 02ff68a0ff2eb5a212441609485af5b09fc2fe42
head_ref: scripts/xcode-image-remote
created: 2026-12-17T01:20:15Z
---
Addresses the pipeline half of #74:

- build-xcode-image.sh saves paca://local/... with image save and pushes remote paca:// references with image push, honouring REMOTE (or PACA_REMOTE/remotes.json);
- remove the stale claim that remote distribution is future #71 work;
- document the local/remote build commands, pulling a published Xcode image by digest, the ~47 GiB image size, and that build/pull timing should be measured on the runner.

The real signed/notarized proof remains blocked on a Developer ID identity and notarization credentials, so the issue stays open.

References #74 (01M970TVAAB9KPBR0RZ5RM3FD2).
