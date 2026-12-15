---
author: keenan
created: 2026-12-15T18:12:28Z
reply_to: ""
---
Implemented and merged as #119 (ad12814).

What landed:
- `--share <host>[:<tag>][:<guest-path>][:ro]` now works on Windows `paca create` and `paca run`.
- Mechanism: HCS `Devices.VirtualSmb` shares host directories over VMBus (`VSMB`), and a short self-cleaning PowerShell helper sent over HvSocket initializes the guest's built-in VSMB redirector and maps each share with Bindflt (`bindfltapi.dll`). No host SMB share, host elevation, host firewall rule, or network adapter is needed.
- Windows parsing/validation: local absolute drive host directory; sanitized unique tag; drive-absolute guest mount path (not a drive root, must not contain `..`); first share defaults to `C:\workspace`, later shares to `C:\paca\<tag>`; explicit `:ro` sets VirtualSmb `ReadOnly`.
- Host paths are never sent to the guest; the guest receives only the share tag and mount path (covered by a unit test).
- Shares persist in `run.json`, print in `create` output, and are validated before boot. Non-empty existing guest mount paths fail with a clear error before `ready`.
- Shares are not pool-eligible (`--pool --share` cold-boots); `--publish`, NAT, and `paca cp` combine with them.
- `paca run --share` is supported on Windows; Linux one-shot runs reject it and point at `paca create --share`.
- Cleanup: mappings live in the VM/HCS compute system; stop/rm/timeout/kill release them, and `paca gc` removes orphaned run dirs. No host-side share, mount, or firewall state is left behind.
- Tests added for HCS VirtualSmb document construction/validation, Windows share validation, guest script host-path non-leakage, run/create pre-boot rejection, pool ineligibility, and Windows `--share` parsing. Docs updated (`docs/windows.md`, `docs/scope.md`, `docs/spikes/hyperv.md`, `README.md`).

Live verification on Windows 11 build 26300 with the prepared Windows 11 26100 VHDX:
- `paca run win --share C:\paca-share-test -- cmd.exe /c type C:\workspace\live.txt` printed the host file; boot 36.7 s, exec 49 ms (about 5 s over the no-share cold boot).
- Two-share `paca create`: read/write `C:\workspace` and read-only `C:\ro`; host edit (`host-live-v3`→`host-live-v4`) was immediately visible in the guest; guest write appeared in the host directory; write to read-only share returned `Access is denied` and did not reach the host.
- Non-empty guest mount path (`C:\paca-spike`) failed with `guest mount path C:\paca-spike must be empty`, left no run directory, and left zero HCS systems.
- `paca rm`, timeout cleanup, and killed VM host + `paca gc` all left zero HCS compute systems, no run directories, and host share directories freely writable.
- `go test ./...`, `go vet ./...`, and Linux cross-build pass.

Closed as complete.
