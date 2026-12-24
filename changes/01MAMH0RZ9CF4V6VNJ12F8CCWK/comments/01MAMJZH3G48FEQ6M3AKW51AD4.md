---
author: keenan
created: 2026-12-24T17:53:29Z
reply_to: ""
---
Follow-up: every PacaFile is now a complete image definition. A local image name in from is rejected, and all builds start from bootstrap media. Scratch UX is simplified: bootstrap accepts a catalog source scalar that also supplies platform, from/build steps are optional, paca init scaffolds from the host catalog with --name/--scratch and no longer accepts --from, cache hits are logged, and --print-plan shows the bootstrap source. All repository recipes were converted to self-contained builds.
