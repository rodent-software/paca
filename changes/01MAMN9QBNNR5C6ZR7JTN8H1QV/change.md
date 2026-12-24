---
title: "Fix unused io import in the darwin builder"
state: open
author: keenan
base: main
head: 25c31cc06d67911eed9598299759f1c85ffe57e8
head_ref: fix/darwin-io
created: 2026-12-24T18:34:00Z
---
The darwin-only build file imported io without using it, which broke macOS host builds of v0.5.0. Remove the import; the Linux and Windows builds were unaffected, and the darwin host binary now compiles on macOS with the Command Line Tools.
