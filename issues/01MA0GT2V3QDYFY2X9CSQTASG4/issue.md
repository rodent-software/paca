---
title: "Windows HCS Linux guest clock is behind when host RTC uses local time"
state: closed
author: keenan
created: 2026-12-16T22:50:45Z
labels:
  - bug
  - hcs
  - v2
  - windows
---
A Debian bookworm Linux guest on Windows/HCS boots with its clock about 8 hours behind the host (host is PST/UTC-8 and Windows keeps the RTC in local time). `apt-get update` inside a Pacafile build fails on the first step:

```
E: Release file for .../dists/bookworm-updates/InRelease is not valid yet (invalid for another 6h 29min 10s). Updates for this repository will not be applied.
E: Release file for .../dists/bookworm-security/InRelease is not valid yet (invalid for another 7h 7min 33s).
```

Repro: on a Windows host whose RTC is local time, build a Linux Pacafile that runs `apt-get update`. I worked around it locally with `-o Acquire::Check-Date=false`, but every Pacafile that installs packages will hit this.

The Linux HCS guest should sync its wall clock from the host (or otherwise account for the local-time RTC), rather than requiring every build step to disable apt date validation.
