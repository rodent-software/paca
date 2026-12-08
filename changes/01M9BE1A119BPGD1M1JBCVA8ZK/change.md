---
title: "Commit live Linux rootfs runs"
state: merged
author: keenan
base: main
head: c024c3e367b63a93204efdf35a87156c67c27790
head_ref: commit-rootfs
created: 2026-12-08T18:18:13Z
merged_base: 3a8ad9469ce172fbd6b9c90c0370458eae80ee95
merged_head: c024c3e367b63a93204efdf35a87156c67c27790
merged_by: keenan
merged_at: 2026-12-08T18:45:09Z
---
Move the rootfs import helpers out of Vole and into Paca, where the image model lives.

`paca image commit` used to work only for `--rootfs copy` runs, whose merged tree is on the host. A `--rootfs disk` or memory run keeps its writes in the guest, so Vole exported `/` with its own tar command, copied the archive out, extracted it, repaired file modes, recreated `/tmp` and `/var/tmp`, imported the tree, and copied the base process config by hand.

This makes `paca image commit` handle a live guest rootfs itself:

- export the merged rootfs through the agent, with the guest run's own kernel and agent;
- stream the tar back to a temporary directory and import it;
- carry the run's `config.json` and `agent.json` into the committed image;
- refuse a stopped guest rootfs with a sentence instead of committing the read-only base layer.

The import path now preserves the archive's permissions instead of the process umask, strips setuid/setgid from files owned by the unprivileged host user, and puts `/tmp` and `/var/tmp` back at 1777 after an export. It streams `--rootfs-tar` instead of reading the whole archive into memory, accepts gzip, and rejects a path that escapes the rootfs.

Tests cover plain and gzip rootfs tar imports (mode 1777 on `/tmp`, no setuid, symlinks, traversal refusal), a directory import with modes restored, committing a host-visible rootfs run, and refusing a stopped guest rootfs. A live `--rootfs disk` Alpine run was committed and booted; `/hello` survived and `/tmp` came back as `drwxrwxrwt`.

After this lands, Vole can drop `ci/execute/paca/rootfs.go` and call `paca image commit` for an image-file build instead of exporting, extracting, importing and repairing the tree itself.
