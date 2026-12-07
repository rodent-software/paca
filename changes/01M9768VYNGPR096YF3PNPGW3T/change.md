---
title: "Align remote environment variables with the CLI flags"
state: merged
author: keenan
base: main
head: 01f6aa6fefc41eccd90966bf6b58286e22f89a40
head_ref: issue/store-env
created: 2026-12-07T02:45:34Z
merged_base: 1ebd5bf4fee92ca8fad99d253623372a826b124f
merged_head: 01f6aa6fefc41eccd90966bf6b58286e22f89a40
merged_by: keenan
merged_at: 2026-12-07T02:56:41Z
---
Follow Paca CR #84:

https://rodent.software/paca/changes/01M9768VYNGPR096YF3PNPGW3T

Runner documentation now matches Paca's short CLI flags:

- `PACA_REMOTE` → `--remote`
- `PACA_PREFIX` → `--prefix`
- `PACA_HOME` → `--home`

The multi-repository mapping is `<PACA_HOME>/remotes.json`; there is no separate
config-path variable. Docs only.
