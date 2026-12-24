# Run your first VM

Run a command in Alpine Linux. Paca boots a VM from an image built on this
host, runs the command, returns its output, and removes the VM when the command
exits.

Start with [Paca installed](install.md#linux-guest-assets). The first Linux guest
downloads the matching guest assets automatically, or pre-install them with
`paca assets install-linux`.

<figure class="doc-figure">
  <a href="../assets/screenshots/quickstart-run.webp" target="_blank" rel="noopener"><img src="../assets/screenshots/quickstart-run.webp" alt="A terminal session showing a disposable paca run returning Linux, then a named quickstart VM with exec commands"></a>
  <figcaption>The quickstart sequence on a Linux KVM host: a disposable run, then a named VM for several commands, and cleanup.</figcaption>
</figure>

## 1. Build the Alpine image on this host

Paca keeps no remote image store and does not pull prebuilt images. Every image
is defined by a self-contained PacaFile and built on the host that runs it. The
built-in catalog names the official Alpine rootfs archive and its pinned
checksum:

```sh
paca image bootstrap alpine-3.22.8-amd64 -t paca-quickstart
```

On an arm64 host use `alpine-3.22.8-arm64` instead. The equivalent recipe is in
`images/alpine-3.22.8-amd64.Pacafile` — just `name` and `bootstrap`:

```sh
paca build -f images/alpine-3.22.8-amd64.Pacafile -t paca-quickstart
```

Paca downloads and verifies the rootfs archive once under
`<PACA_HOME>/cache/bootstrap/`, imports it, installs the guest agent, runs the
recipe's steps, and writes the runnable image directly to
`<PACA_HOME>/vms/paca-quickstart`.

## 2. Run a command

```sh
paca run paca-quickstart -- /bin/busybox uname -s
```

The guest prints:

```text
Linux
```

The `--` separates Paca's options from the guest command. Paca also prints
a boot message on Linux hosts.

## 3. Check the result

List the local images:

```sh
paca image list
```

The output includes `paca-quickstart`. The image remains available for
another run, but the VM from the previous step has been removed.

This demonstrates the three main Paca objects:

- A **Pacafile** defines a complete image: its bootstrap media and optional build steps.
- An **image** is the host-local result under `<PACA_HOME>/vms/<name>`.
- A **run** is a VM started from an image.

## Choose what to do next

- [Run several commands in one VM](runs.md#keep-a-vm-for-several-commands)
  when the commands need the same guest filesystem.
- [Copy files or share a directory](vm-files.md) to exchange data with the
  guest.
- [Build an image with a Pacafile](build-image.md) to add files and tools for
  future runs.
