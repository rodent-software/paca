# Vole macOS jobs with Paca

Paca is macOS-only. This note scopes the Vole integration accordingly: Linux
workflow jobs stay on Podman/Docker/Apple `container`, and a Vole macOS job
runs in a Paca-prepared macOS VM. It is the design context for #25.

## What Vole needs

Vole currently defines every job as a Linux OCI container: a job names an
`image` or `image-file`, the runner starts a container through docker/podman/
nerdctl, and every step is `/bin/sh -c` inside it. `runs-on` labels only select
runners; there is no native macOS job class.

A macOS job therefore needs a companion Vole change before Paca can implement
the backend:

- a job mode that says the steps run on macOS, not in a Linux container;
- a runner capability/label that only an Apple-silicon Mac with Paca can serve;
- no Linux `image` for that job; instead a Paca image name or prepared-image
  reference;
- the same checkout, environment, secrets, event data, cache, artifact,
  timeout, cancellation and exit-status fields the Linux path already has;
- a step model Vole can execute (`/bin/sh` or `/bin/bash`), with logs streamed
  back to the runner.

## What Paca already provides

- Prepared macOS images: an agent installed through launchd, booting under
  Virtualization.framework.
- Persistent `create`/`exec`, the agent protocol with streaming stdout/stderr,
  stdin, signals, users, timeouts and exit statuses.
- Virtiofs shares, `cp` in both directions, deterministic guest networking and
  host-loopback publishing.
- An OCI image path and a documented runtime-spec subset (`create --bundle`,
  `state`, `kill`, `delete`, `--root`).

The gaps are in the job contract, not in the VM primitive: per-job workspace and
cache, per-step environment, event data, artifact collection, cancellation at
the job level, and a clean lifecycle when a runner disappears.

## Job model

One prepared macOS VM per job:

1. Clone the prepared image (clonefile) into the run directory and boot it.
2. Export the job checkout at a fixed guest path over virtiofs.
3. Export the cache at its own path over virtiofs.
4. Exec each step through the agent, with the step's environment and workdir.
5. Copy artifacts out over `paca cp`; stop and delete the VM.
6. Respect the 2-concurrent-macOS-VM cap in the runner's job budget.

This uses the VM as the isolation boundary, which is already Paca's model. It
does not need Linux namespaces, cgroups or a container image inside the guest.

## Signing and secrets

Xcode builds often need certificates, provisioning profiles and notarization
credentials. Those must not live in the base image or a workflow file. The job
contract needs a policy for injecting a temporary keychain, locking it for the
step, and deleting it with the VM. Vole's existing secret-to-environment path is
not sufficient for keychains by itself.

## Milestones

- `M1` Define the Vole macOS job contract and runner routing (Vole change).
- `M2` Implement the Paca macOS backend: clone/boot, workspace/cache shares,
  step exec, artifact copy, stop/delete, VM budget.
- `M3` Run a real macOS workflow (build, test, sign) and document image
  preparation, toolchains, keychain policy, cache behavior, concurrency and
  rollback.

## Non-goals

- Linux jobs. Paca no longer implements a Linux guest/runtime; use Podman or
  Apple `container` for those.
- GUI apps, nested virtualization, or a general container daemon.
- A macOS job class in Paca alone: Vole must define the job before a runner can
  offer it.

## Open questions

- Is the job image a Paca image name, an OCI darwin/arm64 reference, or a
  prepared VM snapshot?
- Does Vole want a per-job macOS label, a separate runner pool, or both?
- How are keychains and signing identities scoped and cleaned up?
- Is a two-VM cap acceptable for the intended CI, or does this need a
  save/restore or pool path?

## Proposed job shape

The Vole job and the Paca invocation can be kept small:

```yaml
jobs:
  build:
    runs-on: [macos]
    macos-image: tahoe-xcode
    steps:
      - run: xcodebuild -scheme App -destination 'platform=macOS' test
      - run: cp -R build/App.app "$VOLE_ARTIFACTS/App.app"
```

Paca's side of that contract is a prepared image plus shares:

```sh
paca create tahoe-xcode --name <job-id> \
  --share "$WORKSPACE:workspace:/workspace" --share "$CACHE:cache:/cache" \
  --share "$RUNDIR:run:/run/vole"
paca exec <job-id> --user admin --cwd /workspace -- /bin/sh -c "<step>"
paca cp <job-id>:/workspace "$ARTIFACTS"
paca stop <job-id>
paca rm <job-id>
```

The guest paths are fixed at `/workspace`, `/cache` and `/run/vole`. macOS
seals `/`, so prepared images get `/workspace` and `/cache` from
`/etc/synthetic.conf` and `/run` is a synthetic symlink to `/private/var/run`.
The runner owns host-side temp dirs and cleanup; Paca owns the VM and agent.

`Scripts/macos-job-proof.sh` exercises that shape on a prepared `tahoe-base`:
workspace and cache shares, two steps with `--user`, `--cwd`, `--env`, a known
exit status, and artifact copy-out. It is a proof of the Paca half, not a Vole
integration: Vole still needs the macOS job field and runner routing.
