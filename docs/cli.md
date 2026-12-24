# CLI reference

Run `paca help` to see the command summary for your installed version.
Use `paca capabilities` to check which features your host supports.

## Command conventions

In the syntax below, angle brackets mark a value you supply and square
brackets mark an optional argument. Put guest commands after `--` so Paca
passes their arguments to the guest.

Most commands that read or write Paca state accept `--home <path>` after
the subcommand. It overrides `PACA_HOME` for that invocation. The default
is `~/.paca` on Linux and macOS, and `%ProgramData%\Paca` on Windows when
`ProgramData` is set.

## Run and manage VMs

| Command | Purpose |
| --- | --- |
| `paca run <image> [options] -- <command>` | Run one command in a Linux, macOS, or Windows guest on a supported host. Paca returns the guest command's exit status and removes the run unless you pass `--keep`. |
| `paca create <image> [options]` | Start a named VM for subsequent commands. Set the name with `--name <run>`. |
| `paca exec <run> [options] -- <command>` | Run a command in an existing VM. |
| `paca cp <source> <destination>` | Copy files or directories. Write the guest side as `<run>:<guest-path>`. |
| `paca ps [--format json]` | List runs. |
| `paca ip <run>` | Print the guest address when the run has one. |
| `paca network log <run>` | Print the JSONL egress policy decision log for a named run. |
| `paca secret set <name>` | Read a secret from stdin or a prompt and store it in the host secret store. |
| `paca secret ls` | List secret names in the host store. |
| `paca secret rm <name>` | Delete a secret from the host store. |
| `paca stop [--force] <run>` | Stop a VM and retain its run data. `--force` kills a wedged VM host. |
| `paca rm [--force] <run>` | Stop a VM and remove its run data. |
| `paca gc [--dry-run]` | Reclaim stale run data. Use `--dry-run` to preview cleanup. |

### VM options

Availability depends on the host and guest. See
[Run and manage VMs](runs.md) for platform examples.

| Option | Commands | Purpose |
| --- | --- | --- |
| `--name <run>` | `run`, `create` | Set the run name. |
| `--cpu <count>`, `--memory <MiB>` | `run`, `create` | Set the guest's virtual CPU count and memory in mebibytes. |
| `--boot-timeout <seconds>` | `run`, `create` | Limit how long Paca waits for the VM to become ready. |
| `--timeout <seconds>` | `run`, `exec` | Limit guest command execution time. |
| `--cwd <path>`, `--user <user>`, `--env K=V` | `run`, `exec` | Set the guest working directory, user, or environment. Repeat `--env` for several variables. User selection depends on the guest. |
| `--stdin` | `exec` | Forward standard input to the guest command. |
| `--network <mode>`, `--publish <host-port>:<guest-port>` | `run`, `create` | Choose guest connectivity and publish TCP ports. See [Network access and ports](linux-networking.md). |
| `--policy <preset\|file>` | `run`, `create` | Repeatable host-enforced egress policy layer, used with `--network nat` on KVM, macOS VZ (Linux and macOS guests), and Windows HCS cells. See [Egress network policy](network-policy.md). |
| `--no-image-policy` | `run`, `create` | Disable the default policy embedded in the image by its Pacafile. |
| `--secret <id>=<source>[,target=<guest-path>]` | `run`, `create` | Mount a host secret read-only in the VM. Repeat for multiple secrets. Prefer `--secret-file` to keep source specifications out of process arguments. See [Secrets](secrets.md). |
| `--secret-file <path\|->` | `run`, `create` | Read `id=source[,target=<guest-path>]` declarations from a file or standard input (`-`). Blank lines and `#` comments are ignored. |
| `--share <host>[:<tag>][:<guest-path>][:ro]` | `create`; `run` for macOS and Windows guests | Mount a host directory in the VM. Linux one-shot runs do not accept shares. See [Copy and share files](vm-files.md). |
| `--kernel <path>`, `--initramfs <path>` | `run`, `create` | Override the installed Linux guest boot assets. |
| `--rootfs <mode>` | `run`, `create` (Linux guests) | Choose how Paca stores writes to a Linux root filesystem. Values include `memory`, `disk`, and `copy`, depending on the host. |
| `--agent <path>` | `run`, `create` | Provide a guest agent override where supported. |
| `--keep`, `--timing` | `run` | Retain run data or report timing, respectively. |
| `--snapshot <name>` | `run`, `create` | Restore a saved macOS VZ or Windows HCS snapshot by name. Restores require `--network none` and reject shares, secrets, and policies; macOS restores also reject publishing ports. |
| `--vtpm` | `run`, `create` | Enable a virtual TPM on a Windows guest on Hyper-V. Mutually exclusive with `--snapshot` and build cache snapshots. |

### Snapshots

See [Snapshots](snapshots.md) for compatible VM settings and restore
behavior.

| Command | Purpose |
| --- | --- |
| `paca snapshot create <image> --name <name> [--cpu <n>] [--memory <MiB>] [-- <command>]` | Save a Windows HCS or Apple silicon macOS VZ guest after running an optional setup command. Restores must use the same CPU and memory. |
| `paca snapshot list [--json]` | List saved snapshots. |
| `paca snapshot inspect <name> [--json]` | Show a snapshot's details. |
| `paca snapshot rm <name>` | Remove a snapshot after all runs that reference it have been removed. |

## Images and stores

An image name identifies a local, runnable image. An artifact reference
such as `paca://local/alpine:latest` identifies a stored image by tag or
digest. See [Find and manage images](images.md) and [Share images](share-images.md).

| Command | Purpose |
| --- | --- |
| `paca image list` | List local runnable images. |
| `paca image inspect <image> [--json]` | Show an image's configuration and source information. |
| `paca image import <name> <source-option>` | Create a local image using one of `--rootfs <dir>`, `--rootfs-tar <file>`, or `--disk <file>`. Set the guest platform with `--os` and `--arch`. Pass `--nvram <file>` with a macOS disk, or `--vtpm` to enable vTPM by default for a Windows guest. |
| `paca image bootstrap <catalog-name>` | Build a scratch base image from a named official-media entry in the built-in catalog (`--list` shows names). `--source <file>` uses local media, `--push`/`-t` publishes the result, and `--check` validates without downloading. |
| `paca image prepare <image>` | Prepare the image's guest agent. The steps differ for [macOS](macos-image.md) and [Windows](windows.md). |
| `paca image commit <run> <image> [--force]` | Save a VM's changes as a new local image on supported platforms. |
| `paca image store` | Print the local artifact store path. |
| `paca image save <image> [--to <reference>]` | Save an artifact in the local store. The default reference is `paca://local/<image>:latest`. |
| `paca image push <image> [--to <reference>] [--prefix <prefix>]` | Publish an artifact to a remote store. |
| `paca image pull <reference> [--name <name>] [--force] [--prefix <prefix>]` | Materialize a stored artifact as a local image. The default name is the last segment of the reference's image path. |
| `paca image prune [--images] [--age <seconds-or-duration>] [--dry-run]` | Remove unreferenced artifact blobs. With `--images`, also consider old pulled images; imported local bases are preserved. |

For `image push --to`, `image pull`, and `build -t`, a reference can be a
logical `paca://...` name or a self-contained Git+LFS locator whose `.git/`
separates the repository URL from the image key, for example
`ssh://git@forge.example.com/paca.git/images/alpine:latest`. Direct locators
need no remote configuration. `--prefix <prefix>` overrides the prefix derived
from `PACA_REMOTE`. See [Share images](share-images.md) for direct locators and
persistent remote configuration.

## Pacafile builds

| Command | Purpose |
| --- | --- |
| `paca init [path]` | Write a starter Pacafile. Uses `--from <reference>` or a single local image when available, or `--scratch <catalog-name>` to generate a from-scratch recipe; prints next steps. |
| `paca build -f <file>` | Build an image from the given Pacafile. |
| `paca build -f <file> --check` | Validate the Pacafile, its local inputs, secrets, and that the base resolves locally without starting a VM. |
| `paca build -f <file> --print-plan` | Validate local files and print the selected platform, resources, resolved base, context, numbered steps, policy, warnings, and target. |
| `paca build -f <file> --pin` | Resolve `from` in the local store or a configured remote and rewrite it with the resolved digest. |
| `paca build --schema` | Print the Pacafile JSON schema. |
| `paca source list` | List cached bootstrap installation media with catalog names, sizes, and paths. |
| `paca source verify <catalog-name>` | Hash a cached catalog source and verify its pinned SHA-256. |
| `paca source prune` | Remove all cached bootstrap installation media and report reclaimed space. |

| Build option | Purpose |
| --- | --- |
| `-t <reference>`, `--tag <reference>` | Set the output reference. The default is `paca://local/<name>:latest`. |
| `--push` | Publish the output to the remote reference supplied with `-t`. |
| `--require-pinned` | Require a digest in the base reference. |
| `--locked` / `--frozen` | Fail if `Pacafile.lock` is missing or would change; never rewrite it. |
| `--no-cache` | Bypass the step cache. |
| `--keep` | Keep a failed builder VM for inspection instead of removing it. |
| `--secret <id>=<source>` | Supply a declared build secret from `store:<name>`, `env:<variable>`, `file:<path>` or `command:<command>`. |
| `--secret-file <path\|->` | Read `id=source` secret declarations from a file or standard input (`-`) so source specifications stay out of process arguments. |

Combining `--check` and `--print-plan` runs full validation and then prints the plan. See the [Pacafile reference](pacafile.md) for file syntax and build behavior.

## Inspect the installation

| Command | Purpose |
| --- | --- |
| `paca help` | Print the command summary. |
| `paca version` | Print the installed version. |
| `paca capabilities [--json]` | Report host resources, backend, and supported runtime features. |
| `paca agent list` | List guest-agent targets and show which are embedded. |
| `paca agent extract <os>/<arch> <path>` | Write an embedded guest agent to a local path. Use a target reported by `paca agent list`. |
| `paca assets install-linux [--home <path>] [--force] [--channel <name>] [--version <tag>] [--base-url <url>]` | Download and verify the release Linux guest asset archive for the host architecture on Linux, macOS, or Windows. Runtime Linux boot paths fetch missing or stale assets automatically unless `PACA_LINUX_ASSETS=offline`. |
