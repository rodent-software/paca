---
author: keenan
created: 2026-12-22T21:07:08Z
reply_to: ""
---
Tested on Windows 11 Pro with Docker Desktop 4.103.0 using the WSL 2 backend (WSL kernel 6.18.58.1, kvm_intel loaded, /dev/kvm in docker-desktop).

- Built the image successfully with Docker BuildKit.
- Confirmed --device /dev/kvm reaches the container.
- paca version and paca capabilities work inside the container (backend kvm, linux/amd64).
- Imported a minimal alpine:3.22 rootfs and booted it: paca run alpine -- /bin/busybox uname -s printed Linux and exited 0.
- --rootfs disk booted, wrote /tmp/x, and exited 0 using the entrypoint-generated scratch template.
- --network nat brought up tap0 at 192.168.127.2 and fetched http://example.com successfully.

One fix was needed for Windows checkouts: CRLF line endings broke the build scripts, so commit f164fbb strips CR in the build stage and on the runtime entrypoint. Also documented the Windows WSL 2 requirement.
