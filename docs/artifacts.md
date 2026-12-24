# Host-local image storage

Paca keeps each built image in one directory under `<PACA_HOME>/vms/<name>`.
There is no manifest/blob chunk store, no Git LFS layout, and no remote image
service. The image is stored in the representation the host hypervisor uses.

## Image directory

| File or directory | Meaning |
|---|---|
| `config.json` | Guest OS, architecture, boot mode, CPU, memory, and runtime defaults. |
| `agent.json` | Paca guest-agent marker (protocol version, port, user, guest OS). |
| `rootfs/` | Linux root filesystem tree on Linux and macOS hosts. |
| `rootfs-layers/` | Linux rootfs archive layer on Windows, where NTFS cannot preserve POSIX modes and symlinks. |
| `disk.img` | macOS raw guest disk. |
| `disk.vhdx` | Windows Hyper-V/HCS guest disk. |
| `nvram.bin` | macOS NVRAM state. |
| `policy.yaml` | Optional default egress network policy. |
| `source.json` | Provenance: PacaFile name and digest, base, builder, version, context digest, policy digest, and build time. |

## Identity and provenance

`paca image inspect <name>` reports an identity digest from the image's
configuration and provenance. `Pacafile.lock` records the input and output
identities used for one build, along with the builder version and context
digest.

Build step caches also stay on the host: Linux snapshots use GNU tar
listed-incremental layers under `<home>/cache/build/snapshots/rootfs/`, macOS
uses APFS clones, and Windows uses local saved-state/differencing-disk
snapshots. `paca image prune` removes old built images and any legacy
`<home>/store` directory from earlier Paca versions.
