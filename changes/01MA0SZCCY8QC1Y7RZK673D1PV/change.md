---
title: "runtime: drop Windows guest support on macOS VZ"
state: open
author: keenan
base: main
head: 3c4dea39f29da9b01b3f26168029a436a35803e1
head_ref: cleanup/drop-windows-vz
closes:
  - 01M9XBZNDXXS1XTWW0GJN0JX8W
created: 2026-12-17T01:30:56Z
---
Removes the macOS VZ Windows guest cell completely, as agreed in #116:

- VZ bridge: remove VZEFIBootLoader/NewWindows, GuestOS/MachineIdentifier fields and Objective-C paca_vz_create_windows
- runtime: remove runWindowsVZ, Windows prepare/copy/capabilities branches and the Windows arm64 proof script; reject Windows images on macOS in Create/Run/Prepare and the platform validator
- agent: remove windows/arm64 embedding/build and the Windows AF_VSOCK listener; Windows HCS keeps windows/amd64 over HvSocket
- import: reject raw Windows disk imports; VHDX import remains
- docs/tests: update scope, README, Windows/artifact/Pacafile/install/Vole docs and refusal tests

Windows guests remain supported through Windows Hyper-V/HCS.
