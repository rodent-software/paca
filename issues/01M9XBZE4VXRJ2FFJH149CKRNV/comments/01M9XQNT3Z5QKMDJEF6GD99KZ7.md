---
author: keenan
created: 2026-12-15T20:53:02Z
reply_to: ""
---
Implemented and merged as #122 (61dda5c).

State-file preparation decision:
- No elevated host setup is needed for day-to-day vTPM guests. Testing showed `computecore.dll!HcsCreateEmptyRuntimeStateFile` succeeds from the Medium-IL `Hyper-V Administrators` token, while `HcsCreateEmptyGuestStateFile` returns `Access denied` (0x80070005), matching hcsctl#108.
- An empty VMGS file (4,194,816 bytes) produced by `HcsCreateEmptyGuestStateFile` in a Windows guest is portable to the host; HCS accepted it and wrote per-VM vTPM state into it. Paca now embeds a gzip-compressed, SHA-256-verified fixture of that empty VMGS and creates a fresh per-run `vm.vmgs` from it, plus a fresh `vm.vmrs` through `HcsCreateEmptyRuntimeStateFile`.
- Both files live in the run directory (`<home>/runs/<name>`) and are removed with the run; no host-global state files or registry entries are created. No elevated helper or packaged host service is required.

HCS finding on build 26300:
- With `EnableTpm: true` + `GuestState` + `GuestStateOnly`, an HCS guest fails to start with `The group or resource is not in the correct state` (0x8007139F) when both UEFI `BootThis` and `Memory.Backing` are present (this also explained earlier copied-state start failures). Omitting both makes UEFI discover the SCSI disk and the vTPM guest boots with Secure Boot. Non-vTPM documents are unchanged.
- Missing state files still fail HCS create with worker event 3040 / `0x80070002`; vTPM start now validates that the state files exist before create and calls `HcsGrantVmAccess` on them.

Wiring:
- `internal/hypervisor/hcs`: `Options`/`Spec` `EnableTPM`, `GuestStatePath`, `RuntimeStatePath`; JSON `GuestState` and `SecuritySettings` (`EnableTpm`, `Isolation.IsolationType = GuestStateOnly`); vTPM omits `BootThis`/`Memory.Backing`; state file existence check and VM access grants; new `CreateEmptyGuestStateFile` fixture writer and `CreateEmptyRuntimeStateFile` wrapper.
- `internal/runtime`: `run.State.VTPM`, `CreateOptions`/`RunOptions` `VTPM`; per-run state creation/validation; image-config default via `artifact.Config.VTPM`; rejects `--vtpm` with `--snapshot`, `--pool`, build-cache restore and rejects `paca snapshot create` on vTPM-default images before boot; pool fill/claim rejects vTPM images/options early; `paca capabilities` reports `vtpm true`. Linux runs and Darwin create reject `--vtpm`.
- CLI/image: `paca run --vtpm`, `paca create --vtpm`, `paca image import --vtpm`, `paca image prepare --vtpm` (marks an existing prepared image), `paca image inspect` shows vTPM default; usage updated. Explicit enable only; existing images default false.
- Pacafile: `build.vtpm: true` (Windows only, rejected on other guest platforms by Resolve), schema updated; Windows builder boots with vTPM, logs `paca: step caching is disabled for vTPM builds` (step cache cannot capture vTPM state yet), and records `"vtpm": true` in the output image config.

Tests added:
- HCS config JSON shape for vTPM (GuestState/SecuritySettings/GuestStateOnly; BootThis and Memory.Backing absent), `Options.validate` cases, empty VMGS fixture size/header/directory error.
- Runtime pre-boot rejections (`--vtpm` with snapshot/pool/cache snapshot; vTPM image config with snapshot/pool/snapshot create; pool fill VTPM image/option), per-run state file creation/validation.
- Image import VTPM config and non-Windows rejection; Pacafile `build.vtpm` parse/resolve/schema/non-Windows rejection; Windows builder validation; pool VTPM test.
- Gates: `go test ./...`, `go vet ./...`, Linux cross-build pass.

Measured and verified live on `rodent-2` (Windows 11 build 26300, prepared Windows 11 26100 image, Medium-IL non-elevated token):
- `paca run win --vtpm`: boot 31.2 s; guest `Get-Tpm` returned `TpmPresent=True`, `TpmReady=True`, `TpmEnabled=True`, `ManufacturerIdTxt=MSFT`, `Win32_Tpm.SpecVersion = 2.0, 0, 1.38`; `Confirm-SecureBootUEFI=True`.
- `paca create win --vtpm --name vtpm1`: exec `Confirm-SecureBootUEFI=True` and `Get-Tpm` present/ready/enabled; stop+rm removed run dir including `vm.vmgs`/`vm.vmrs`; zero HCS systems.
- Image config default: `paca image prepare winvtpm --vtpm` then `paca run winvtpm` without flag saw `SB=True`, `TPM=True`; `paca image import tinywin --os windows --disk ... --vtpm` recorded `"vtpm": true`, and Linux import with `--vtpm` was rejected.
- Pacafile `build.vtpm: true`: build step printed `PACA_VTPM_OK present=True ready=True sb=True spec=2.0, 0, 1.38`; logged `paca: step caching is disabled for vTPM builds`; output artifact config contains `"vtpm": true`; no build run/cache directories or HCS systems left.
- Non-vTPM default: `paca run win` still booted and left no `vm.vmgs`/`vm.vmrs`.
- Rejections pre-boot: `paca snapshot create` on vTPM image (`snapshot create does not support vTPM images yet`), `paca run --vtpm --snapshot` (`--vtpm cannot be combined with --snapshot`), `paca create --pool`/`paca pool fill --image` on vTPM image (`--vtpm cannot be combined with --pool`) with no pool record or HCS system created.
- Cleanup: killed a vTPM daemon (`taskkill /F`), waited, `paca gc` removed run dir and both state files; zero HCS compute systems, no `vm.vmgs`/`vm.vmrs` under the home, and no `Virtualization\ComputeSystems` registry key. Also removed the temporary Hyper-V probe VM and all scratch VMs/state files.

Known limits (documented): vTPM is ephemeral per run; snapshot profiles, warm pool and Windows build-cache snapshots do not carry vTPM state and reject combinations. Host build 26300 vTPM config omits BootThis/Memory.Backing. Remaining Windows follow-ups: #116 Windows guests on KVM/VZ, #117 packaging/installer.
