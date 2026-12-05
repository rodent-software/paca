---
author: keenan
created: 2026-12-05T17:12:43Z
reply_to: ""
---
Tart-parity phases are now open as stacked change requests. Merge bottom-up;
each later request states the branch it is based on.

1. network-off and VM limits: Vole #438 / Paca #43
2. registry image pull: Vole #439
3. image-file VM recipes: Vole #440 / Paca #44
4. Xcode image build and push: Paca #45
5. signing keychain from Vole secrets: Paca #46 (real-certificate proof still blocked)
6. copy the job tree in and out: Vole #441 / Paca #47
7. reclaim pulled images by age: Vole #442 / Paca #48
8. force cleanup of a wedged VM host: Vole #443 / Paca #49

Still outside these phases: a signed/notarized artifact (no identity on this
host), a measured Tart-head-to-head, services (no macOS service image), and
copy-out deletion propagation (Paca cp extracts over the host tree).
