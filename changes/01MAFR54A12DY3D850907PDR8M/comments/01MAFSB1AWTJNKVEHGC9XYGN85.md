---
author: keenan
created: 2026-12-22T21:08:26Z
reply_to: ""
---
Tested whether the same container path works on a macOS host (Apple M1 Pro, macOS 26.6.2, Docker Desktop 4.4.2, linux/arm64):

- The new image builds on Docker Desktop and `paca version` / `paca capabilities` run (reporting the `kvm` backend inside the Linux container).
- Linux guests cannot boot: the Docker Desktop Linux VM has no `/dev/kvm`, even with `--privileged`, and `--device /dev/kvm` fails with `no such file or directory`. `VZGenericPlatformConfiguration.isNestedVirtualizationSupported` is `false` on this M1 Pro, so nested virtualization is unavailable too. Paca's Linux backend has no emulation/TCG fallback and refuses the run.
- macOS guests cannot boot from a Linux container at all. The macOS path is the Darwin `paca` binary using Virtualization.framework with the `com.apple.security.virtualization` entitlement, which a Linux container cannot access.

So a macOS-host Dockerfile is only useful for running the CLI, not for booting guests. Linux guests would require newer Apple silicon (nested virtualization supported, plus a container runtime that exposes `/dev/kvm`, which Docker Desktop does not do by default), and macOS guests still need a native macOS install (or a macOS VM host, not a Docker container). The note in docs/docker.md pointing macOS users to the native install is correct.
