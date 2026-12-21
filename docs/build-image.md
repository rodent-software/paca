# Build images with Pacafiles

A Pacafile names a base image and the steps Paca runs to produce a new
image. The build records the base and output digests in `Pacafile.lock`.

<figure class="doc-figure">
  <a href="../assets/screenshots/pacafile-build.webp" target="_blank" rel="noopener"><img src="../assets/screenshots/pacafile-build.webp" alt="A Pacafile build terminal showing a valid Linux recipe, a cached build step, and a pinned output artifact digest"></a>
  <figcaption>A cached Pacafile build on Linux: validate the recipe, reuse the step cache, and produce a pinned artifact.</figcaption>
</figure>

## Linux images

Add a file to Alpine and read it back from a fresh VM. Start in an empty
directory after pulling the Alpine image in the
[quickstart](quickstart.md).

### 1. Save a local base

Paca builds from a stored artifact. Save the materialized image from the
quickstart under a local reference.

```sh
paca image save paca-quickstart --to paca://local/paca-quickstart:latest
```

### 2. Write and build the Pacafile

Save this file as `Pacafile`. Setting `platform.os` selects a Linux guest;
Paca uses the host architecture when `platform.arch` is omitted.

```yaml
name: paca-hello
from: paca://local/paca-quickstart:latest
platform:
  os: linux
build:
  steps:
    - run: echo hello > /hello.txt
```

```sh
paca build -f Pacafile --check
paca build -f Pacafile
```

The first command validates the file. The second starts a build VM, runs the
step, and saves the result as `paca://local/paca-hello:latest`. It also writes
`Pacafile.lock` with the resolved base and output digests.

### 3. Run the result

`paca build` materializes the local target, so the new image is immediately
available under its name:

```sh
paca run paca-hello -- /bin/busybox cat /hello.txt
```

The guest prints `hello`. The file came from the new image, so it is available
each time you start a VM from that image.

## Windows images

Save the [prepared Windows image](windows.md) into the local artifact store
before building.

```powershell
paca image save win-base --to paca://local/win-base:latest
```

From `examples/windows` in a Paca checkout, build the
[example Pacafile](https://rodent.software/paca/blob/main/examples/windows/Pacafile)
and run the result.

```powershell
paca build -f Pacafile
paca run win-example -- cmd.exe /c type C:\Windows\Temp\paca-build\seen.txt
```

Windows build commands default to `cmd /c`. Step caching requires network
mode `none` and a guest without vTPM. See the [Pacafile reference](pacafile.md)
for build options and the rules for caching individual steps.

## macOS images

Save a [prepared macOS image](macos-image.md) with
`paca image save tahoe-base --to paca://local/tahoe-base:latest`. Use that
reference as `from` and set `platform.os: macos` and
`platform.arch: arm64`. Build the result as in the Linux example; the local
target is materialized, so it is immediately runnable with `paca run` or from
[a named VM](runs.md#keep-a-vm-for-several-commands). See the
[Pacafile reference](pacafile.md) for copy steps, secrets, and caches.

When the image is ready for another host or for CI,
[share it through a remote store](share-images.md).
