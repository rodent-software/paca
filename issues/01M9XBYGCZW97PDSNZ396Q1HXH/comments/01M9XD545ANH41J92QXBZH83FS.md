---
author: keenan
created: 2026-12-15T17:49:09Z
reply_to: ""
---
Implemented and merged as #118 (8cb3f42).

What landed:
- Minimal HCN binding over `computenetwork.dll` (`internal/hcn`): shared NAT network `paca-nat`, static endpoint create/delete, endpoint enumeration, orphan cleanup, and cross-process locking. HCN works from the Medium-IL `Hyper-V Administrators` token even though `Get-HnsNetwork` returns `Acess is denied`; no elevation is needed for HNS/HCN operations.
- HCS config now supports `NetworkAdapters.Default` with `EndpointId` + `MacAddress`; `internal/runtime/windows_network.go` handles endpoint allocation, MAC generation, guest NIC configuration through the agent (static IP/prefix/gateway/DNS, Private profile, address verification), and endpoint/network cleanup.
- `paca run`/`create --network nat`, `paca ip <run>`, `paca ps` guest IP display, run-state endpoint/address fields, and `paca capabilities` network `none, nat`.
- Cleanup on normal stop/rm, run cleanup, timeout, killed VM host + `paca gc`, and orphaned endpoint cleanup. The shared network and host `vEthernet (paca-nat)` are removed when the last endpoint goes away. No firewall policy is created.
- `build.network: nat` supported by the Windows Pacafile builder; `--pool` with `--network nat` and `pool fill --network nat` rejected before boot. `--network none` remains the default and warm-pool profile.
- Docs updated (`docs/windows.md`, `docs/scope.md`, `docs/spikes/hyperv.md`, `README.md`).

Live verification on Windows 11 build 26300:
- Cold `paca run --network nat -- cmd.exe /c echo nat-run-ok` succeeded in 38.6s; guest got `192.168.42.2/24`, gateway `192.168.42.1`.
- Guest reached `http://example.com` and `https://example.com` (HTTP 200), resolved DNS, connected to `1.1.1.1:443`, and read the host OpenSSH banner on `192.168.42.1:22`. Host firewall rules still govern arbitrary host-side ports; a Node test listener on port 19090 was blocked until an allow rule exists, as expected, and Paca leaves no firewall policy.
- Two concurrent `paca create --network nat` runs got distinct IPs (`192.168.42.2`/`.3`); stopping one removed only its endpoint and kept `paca-nat` for the other; stopping the second removed the network and vEthernet adapter.
- `--publish` with `--network nat` worked (host curl reached a guest TCP server).
- Killed VM host left the endpoint for `paca gc`, which removed endpoint, network, and adapter; timeout cleanup left zero HCS systems, runs, endpoints, networks, or adapters.
- `go test ./...`, `go vet ./...`, and Linux cross-build pass.

Closed as complete.
