# Run your first VM

Run a command in Alpine Linux. Paca boots a VM from an image, runs the
command, returns its output, and removes the VM when the command exits.

Start with [Paca installed](install.md#linux-guest-assets). The first Linux guest downloads the matching guest assets automatically, or pre-install them with `paca assets install-linux`.
You also need Git and SSH access to the Paca repository on Vole.

<figure class="doc-figure">
  <a href="../assets/screenshots/quickstart-run.webp" target="_blank" rel="noopener"><img src="../assets/screenshots/quickstart-run.webp" alt="A terminal session showing a disposable paca run returning Linux, then a named quickstart VM with exec commands"></a>
  <figcaption>The quickstart sequence on a Linux KVM host: a disposable run, then a named VM for several commands, and cleanup.</figcaption>
</figure>

## 1. Pull the Alpine image

Choose the command for your host architecture. Both commands give the image
the local name `paca-quickstart`.

On an x86-64 Linux PC, an Intel Mac, or Windows:

```sh
paca image pull ssh://git@rodent.software/paca.git/images/alpine:3.22.8-amd64 --name paca-quickstart
```

On an Apple silicon Mac, or on arm64 Linux (the arm64 Linux KVM host backend is experimental):

```sh
paca image pull ssh://git@rodent.software/paca.git/images/alpine:3.22.8-arm64 --name paca-quickstart
```

On Windows, run the x86-64 command in PowerShell. The locator is
self-contained: the URL through `.git` is the Git+LFS repository and the rest is
the image key, tag, or digest.

Paca prints the image digest and stores the runnable image as
`paca-quickstart`. Later commands can use that name without fetching the
image again.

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

- An **image** supplies the guest's starting filesystem and configuration.
- A **run** is a VM started from an image.
- An **artifact** is an image stored under a `paca://` reference so Paca can
  save, pull, build, or share it.

## Choose what to do next

- [Run several commands in one VM](runs.md#keep-a-vm-for-several-commands)
  when the commands need the same guest filesystem.
- [Copy files or share a directory](vm-files.md) to exchange data with the
  guest.
- [Build an image with a Pacafile](build-image.md) to add files and tools for
  future runs.
