# Pacafile examples

These examples are templates. They contain a placeholder base digest; replace
it with the digest printed by `paca image save` before building.

## Linux

The Linux example needs a Linux rootfs base:

```sh
paca image import linux-base --rootfs /path/to/rootfs --os linux --arch amd64
paca image save linux-base --to paca://local/linux-base:latest
```

Copy the printed base digest into `linux/Pacafile`, then:

```sh
cd linux
paca build -f Pacafile --check
paca build -f Pacafile
```

The build copies `hello.txt` into the rootfs, runs it, and writes a cached
`/built` marker.

## macOS

The macOS example needs a prepared macOS disk and NVRAM, imported on Apple
silicon:

```sh
paca image import macos-base --disk /path/to/disk.img --nvram /path/to/nvram.bin --os macos --arch arm64
paca image save macos-base --to paca://local/macos-base:latest
```

Copy the printed base digest into `macos/Pacafile`, then:

```sh
cd macos
paca build -f Pacafile --check
paca build -f Pacafile
```

Both examples use `cache: true` on the final step. They do not use `--push`;
builds stay in the local artifact store.
