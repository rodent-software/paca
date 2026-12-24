# Build images with Pacafiles

A Pacafile names a base image and the steps Paca runs to produce a new
local image. Paca writes the result directly to `<PACA_HOME>/vms/<name>` and
records the base and output identities in `Pacafile.lock`.

<figure class="doc-figure">
  <a href="../assets/screenshots/pacafile-build.webp" target="_blank" rel="noopener"><img src="../assets/screenshots/pacafile-build.webp" alt="A Pacafile build terminal showing a valid Linux recipe, a cached build step, and a built local image"></a>
  <figcaption>A cached Pacafile build on Linux: validate the recipe, reuse the step cache, and write a host-local image.</figcaption>
</figure>

## Linux images

Build a base image locally first, for example the Alpine image from the
[quickstart](quickstart.md):

```sh
paca image bootstrap alpine-3.22.8-amd64 -t paca-quickstart
```

### 1. Write the Pacafile

Save this file as `Pacafile`. Setting `platform.os` selects a Linux guest;
Paca uses the host architecture when `platform.arch` is omitted.

```yaml
name: paca-hello
from: paca-quickstart
platform:
  os: linux
build:
  steps:
    - run: echo hello > /hello.txt
```

The base is the local image `paca-quickstart`. Build every base image from its
own PacaFile on the host; `from:` never names a remote repository.

### 2. Build the image

```sh
paca build -f Pacafile --check
paca build -f Pacafile
```

The first command validates the file and checks that the local base exists. The
second starts a build VM, runs the step, and publishes the result as the local
image `paca-hello`. It also writes `Pacafile.lock`.

### 3. Run the result

The new image is immediately available under its name:

```sh
paca run paca-hello -- /bin/busybox cat /hello.txt
```

The guest prints `hello`.

## Windows images

Build a Windows base image from its PacaFile on a Windows Hyper-V/HCS host (see
[Prepare a Windows image](windows.md) or the catalog recipe
`images/windows-11-enterprise-eval-amd64.Pacafile`), then use that local name as
`from:`. From `examples/windows` in a Paca checkout, build the example and run
it.

```powershell
paca build -f Pacafile
paca run win-example -- cmd.exe /c type C:\Windows\Temp\paca-build\seen.txt
```

Windows build commands default to `cmd /c`. Step caching requires network
mode `none` and a guest without vTPM. See the [Pacafile reference](pacafile.md).

## macOS images

Build a macOS base image from its PacaFile on an Apple silicon host (see
[Build a macOS image](macos-image.md)), then use that local name as `from` and
set `platform.os: macos`, `platform.arch: arm64`. Build the result as in the
Linux example; the new local image is immediately runnable with `paca run` or
from a [named VM](runs.md#keep-a-vm-for-several-commands).

To move a recipe to another host, commit the PacaFile and build it there. Paca
does not push or pull images.
