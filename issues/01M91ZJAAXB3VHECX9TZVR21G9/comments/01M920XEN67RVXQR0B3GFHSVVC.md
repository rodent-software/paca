---
author: keenan
created: 2026-12-05T02:35:45Z
reply_to: ""
---
M1 now has its persistent half (CR #30): `paca create` falls back to SSH for an
unprepared Linux image, keeps the VM alive, and serves create/exec/stop/rm with
shares, cwd/env, --user and exit statuses. Script:
Scripts/linux-persistent-proof.sh.

This is deliberately a stepping stone: output is buffered per exec, stdin/
signals are not forwarded, `start`/`cp` are unsupported, and the guest password
is in the run's 0600 state file. The Linux agent remains the cleanup path, and
M2 (a real workflow image rootfs instead of Alpine/Ubuntu) is still open.

The rootfs proof (#28) and persistent run (#30) together mean a Vole-style job
VM can exist; what is missing for the shim is M2 and the streaming/agent
details.
