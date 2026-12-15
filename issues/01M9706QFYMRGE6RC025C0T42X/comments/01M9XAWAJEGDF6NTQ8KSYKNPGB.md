---
author: keenan
created: 2026-12-15T17:09:24Z
reply_to: ""
---
Windows HCS runtime, image commit, Pacafile builder and agent-tunnelled publish are implemented and verified on Windows 11 Pro build 26300.

Merged:
- #107 (0b9a358): HCS lifecycle, HvSocket agent transport, Windows agent service, run/create/exec/cp/stop/rm/ps/gc, image prepare marker.
- #108 (09ca667): `paca image commit` (flush guest, stop, flatten differencing VHDX without mutating the sealed base), Windows Pacafile builder (run/copy/env/cwd/secrets, declared caches copied in/out via agent, digest-pinned bases, save/push, Pacafile.lock), unsupported-step pre-boot validation, build-VM parent watch, docs/windows.md base-image and builder runbook, examples/windows/Pacafile, Windows resolve/host checks.
- #109 (1ff4cb7): `--publish <host>:<guest>` for Windows run/create through agent loopback (no guest network adapter required).

Live verification on the prepared Windows 11 Enterprise Evaluation 26100.1742 x64 VHDX:
- Full Windows Pacafile build succeeded (~3m30s including 16 GiB VHDX flatten and artifact save), including context copy, cmd.exe run steps, env/cwd, a secret visible only during its step, and a declared cache copied out and back in.
- Pulled the built artifact (`paca image pull paca://local/win-built:latest`) and booted it with `paca run`: output files written by the build steps were present (32s cold boot).
- Failed build step left no run directories and 0 HCS compute systems; killed build process stopped its HCS VM, `paca ps` showed the orphan run, and `paca gc` removed it; `paca run` timeout cleaned up with 0 HCS systems.
- `--publish` verified through both `paca create` and `paca run`: host curl to 127.0.0.1 reached a guest PowerShell TCP server on loopback and returned the response.
- `go test ./...` and `go vet ./...` pass on the Windows host; Linux cross-build passes.

Open-question decisions:
- Base image path: local VHDX import only for now; user supplies licensed Windows media and installs `paca-agent.exe` as service `paca-agent`; `paca image prepare` records the marker without modifying the disk. Documented in docs/windows.md.
- `--publish` uses agent-tunnelled host/guest loopback; NAT networking, guest IP and HNS endpoints remain unimplemented.
- Reboot is not supported by the Windows builder and fails before boot; first builder milestone does not need it.
- Tested support floor: Windows 11 Pro/Enterprise x64 build 26300; Server expected but unvalidated; vTPM omitted (needs elevated GuestState file creation).

Remaining non-blocking follow-ups: HNS NAT/guest IP, host directory shares, snapshot restore / warm pool for the Windows p95≤2s target, per-step build cache (documented as unsupported with warning), Windows HCS vTPM state files, and packaged Windows installers. Acceptance criteria for this issue are met, so closing.
