---
title: "Add an explicit licence (Apache-2.0)"
state: closed
author: keenan
created: 2026-12-05T16:03:27Z
labels:
  - deployment
---
The repository has no `LICENSE`, which means all rights reserved by default: nobody
can legally use, modify or ship Paca. That is the same class of problem the
project exists to escape.

Vole is Apache-2.0; Paca should be Apache-2.0 so a site can depend on it, vendor
it and modify it without asking. Add the licence file, the copyright line and a
short "Licence" section in the README.

Blocks: this repo cannot be a dependency of Vole or of anyone else until it has a
licence, which is the point of replacing Tart (see `docs/tart-parity.md`).
