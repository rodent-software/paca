# Secrets

Paca can keep secret values in a host store and mount selected values
read-only into a guest. The real value stays on the host side; the guest sees
the mounted file and can use it from applications and build steps.

Once a secret is mounted, any process in the guest can read it. That access is
left to you: Paca does not restrict which guest user or process can read a
mounted secret, and a process that copies the value into the guest rootfs can
still put that copy into an image. Mounting prevents Paca from copying the
secret into the guest; it is not a sandbox around the guest's use of the
value.

## Host secret store

Store values on the host with:

```sh
paca secret set github-token        # reads the value from stdin or a prompt
paca secret ls
paca secret rm github-token
```

`paca secret set` never accepts the value as a command-line argument or reads
it from an environment variable.

The store backend is selected by `PACA_SECRET_STORE`:

- `auto` (default): macOS Keychain, Linux Secret Service when `secret-tool` is
  available, Windows Credential Manager, or the permission-protected file store
  when no platform store is available.
- `keychain`: macOS Keychain.
- `secret-service`: Linux Secret Service through `secret-tool`.
- `credential-manager`: Windows Credential Manager.
- `file`: a host directory under `<PACA_HOME>/secrets` with directory mode
  `0700` and file mode `0600`. This is the headless/Linux fallback and is
  useful in tests.

Values can also come from host sources without being stored in Paca's store:

- `store:<name>`: a value in the host secret store.
- `env:<VAR>`: a host environment variable at run/build start.
- `file:<path>`: a host file.
- `command:<command>`: the standard output of a host shell command, with one
  trailing newline removed. The command has a 30 second timeout and its stderr
  is not included in errors.

## Runtime mounts

Pass `--secret` to `paca run` or `paca create`:

```sh
paca run my-image \
  --secret github-token=store:github-token \
  -- cat /run/secrets/github-token
```

The value is staged on the host for the life of the run in a directory outside
the run directory, with mode `0700` for the directory and `0600` for each
secret file. It is exported to the guest as a read-only mount and linked at the
configured target path. The default target is `/run/secrets/<id>` for Linux and
macOS guests and `C:\paca\secrets\<id>` for Windows guests. Choose an explicit
absolute target with:

```sh
paca run my-image \
  --secret github-token=store:github-token,target=/run/secrets/token \
  -- cat /run/secrets/token
```

On Linux and macOS the target is a symbolic link to the read-only mount, or a
read-only bind mount when a file already exists at the target. On Windows it is
a symbolic link into the read-only VSMB secret share. The hidden transport
directory is under `/paca/secrets/<tag>` on Linux and macOS and
`C:\ProgramData\Paca\Secrets\<tag>` on Windows.

Secret values are never placed in guest environment variables, process
arguments, run state, logs, image commits or cache snapshots. `paca create`
prints the secret ID and guest target but never the source value or staging
path.

Named runs keep the secret declaration in `run.json` as an ID, source
specification and target only. Stopping a run removes the host staging
directory. Starting it again re-resolves the source from the host store, so a
rotated value is picked up on restart. One-shot runs stage a fresh value each
time. `paca gc` removes stale staging directories left by a crash or forced
kill.

## Image and build guarantees

Secret mounts are runtime-only host shares. Paca excludes the hidden secret
transport root and every configured secret target from Linux rootfs exports and
image commits, in addition to ordinary `--share` mounts. Secret mount contents
are never part of a guest disk, image layer, rootfs export or build cache
snapshot. Host staging lives outside the run directory so snapshots of the run
directory cannot capture it.

Pacafile build secrets use the same model. Declare the secret and its target in
the Pacafile and supply its source on the command line:

```yaml
build:
  secrets:
    token: /run/secrets/token
  steps:
    - run: cat /run/secrets/token
```

```sh
paca build -f Pacafile --secret token=store:github-token
```

Declared build secrets are mounted read-only when the build guest starts and
linked at their targets; values are not copied into the step's rootfs. A step
that references a secret is not cached, matching the existing cache rule.

Multiple secrets with the same target parent are supported; each secret has its
own source/target pair. Mounts are read-only, so the guest cannot modify the
host staging files.

## Warm pools and snapshots

Runs with secret mounts are not eligible for warm pools, and `--secret` cannot
be combined with `--pool` or snapshots. Snapshots and images contain no guest
secret mount itself. A secret value copied by a guest workload into its own
filesystem is ordinary guest data and can be committed; keep that copying out
of images if it matters to you.

## Registry and remote credentials

Paca image pull/push and Git LFS HTTP remotes use host-side credentials and
redaction directly on the host. They do not need a guest secret mount; supply a
token through the host store or the existing remote credential options.

## Scope and limitations

- Mounting a secret gives every guest process that can read the target access
  to the value. Paca does not enforce in-guest access control.
- This feature does not intercept network traffic, substitute placeholders,
  inspect TLS, or bind secrets to approved hosts or headers.
- SSH agent forwarding is not part of secret mounts.
- Secrets are mounted as files, not environment variables. Use an explicit
  guest command or application configuration to read the file.
