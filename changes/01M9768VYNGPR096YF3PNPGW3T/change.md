---
title: "Rename the remote store environment variables"
state: open
author: keenan
base: main
head: 01f6aa6fefc41eccd90966bf6b58286e22f89a40
head_ref: issue/store-env
created: 2026-12-07T02:45:34Z
---
Follow Paca CR #84:

https://rodent.software/paca/changes/01M9768VYNGPR096YF3PNPGW3T

Runner documentation now uses the renamed Paca remote-store variables:

- `PACA_STORE_URL`
- `PACA_STORE_CONFIG`

`PACA_STORE_PREFIX` is gone: Paca derives the one-repository reference prefix
from `PACA_STORE_URL`; `PACA_STORE_CONFIG` handles aliases and multiple
repositories. Paca Git LFS remains the transport; the variable prefix names the
artifact store instead of the implementation. Docs only.
