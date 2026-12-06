---
title: "Tracking: Pacafile image definition and build frontend"
state: open
author: keenan
created: 2026-12-06T22:38:08Z
labels:
  - tracking
  - v2
---
Paca can pull, prepare and commit images, but it cannot yet let a user declare an
image and rebuild it repeatably. This issue tracks a universal Pacafile
definition and build frontend for Linux, macOS and Windows guests.

## Goal

One versioned definition and one CLI that build deterministic, OCI-packaged
images for every supported guest, while keeping OS differences explicit.

A user should be able to write one Pacafile, run `paca build`, and get an image
that `paca run` or `paca create` can boot. The same schema should cover a Linux
rootfs image, a macOS disk image and a Windows VHDX image; the planner should
reject a step or target that the selected backend cannot honour before a VM
boots.

## Why now

- Image acquisition is currently pull / `image prepare` / `image commit`. The
  last two are manual, backend-specific and macOS-first.
- Vole's macOS job path needs reproducible Xcode images rather than a hand-built
  image on one host (#25).
- Linux has a working rootfs microVM but no supported way to derive a custom
  image from it.
- Users expect an image definition file; a CLI that only accepts pre-built
  images is a gap in the product.
- The OCI output contract is already in place; a build frontend can produce the
  same manifests and blobs instead of creating another runtime format.

## Scope change

`docs/scope.md` currently lists "Building images from Dockerfiles/Containerfiles"
as a non-goal. This issue proposes a narrower replacement:

> Paca is not a Dockerfile/BuildKit implementation. It builds VM images from an
> explicit, versioned Pacafile, and may delegate Linux rootfs construction to an
> existing OCI builder.

That change needs to be accepted in the scope document before implementation
starts.

## Proposed design

### Format

- YAML, strict schema, versioned:
  `apiVersion: paca.dev/v1alpha1`, `kind: Image`.
- One target per Pacafile initially. A `targets:` matrix is a possible later
  extension, not v1.
- Unknown fields are errors. `paca build --check` validates without building.

### Schema

```yaml
apiVersion: paca.dev/v1alpha1
kind: Image

metadata:
  name: ci-macos

spec:
  platform:
    os: macos          # linux | windows | macos
    arch: arm64
    boot: disk         # rootfs | disk
    diskFormat: raw    # raw | vhdx; inferred where possible

  from:
    image: ghcr.io/acme/tahoe-base@sha256:...

  resources:
    cpu: 4
    memory: 8GiB
    disk: 64GiB

  context:
    dir: .
    ignore: .pacaignore

  build:
    workdir: /workspace
    user: admin
    shell: /bin/sh -euc
    network: nat
    timeout: 30m

    secrets:
      - id: registry-token
        target: /run/secrets/registry-token

    caches:
      - id: xcode-cache
        target: /var/cache/xcode

    steps:
      - copy:
          from: scripts
          to: /tmp/scripts

      - run: |
          /tmp/scripts/install-xcode.sh
        timeout: 20m

      - reboot:
          timeout: 5m

      - run: /usr/bin/true

  image:
    env:
      PATH: /usr/bin:/bin
    workingDir: /workspace
    user: admin
    annotations:
      org.acme.source: paca

  output:
    type: oci
    ref: ghcr.io/acme/ci-macos:latest
```

### Steps

Keep the vocabulary small and explicit:

- `run`: execute inside the guest. `shell` is explicit when the command is a
  string; `command: []` is the alternative. Non-zero exit fails the build.
- `copy`: copy from the build context into the guest, with mode/owner where the
  guest supports them.
- `reboot`: disk-backed VM targets only; wait for the agent to return.
- Step modifiers: `cwd`, `user`, `env`, `timeout`, `secrets`, `caches`.
- No host commands, no implicit shell translation, no cross-OS emulation.

### Platform capabilities

The schema is universal; the planner is platform-aware:

| Capability | Linux rootfs | macOS disk | Windows disk |
|---|---|---|---|
| `run`, `copy`, `env`, `user` | yes | yes | yes |
| `reboot` | no | yes | yes |
| `secret` mount | yes | yes | yes |
| `cache` | yes | yes | yes |
| output | OCI rootfs | disk + NVRAM | VHDX |
| build host | Linux KVM/OCI builder | Apple silicon | Windows/Hyper-V |

An unsupported step is an error, not a no-op. A macOS Pacafile cannot be built
on Linux; a Windows HCS image needs Windows.

### Output

- Keep OCI as the output contract.
- Linux: standard OCI image.
- macOS: Tart-compatible media types for ecosystem compatibility, or a Paca VM
  artifact with disk/NVRAM descriptors. Decide the default before P2.
- Windows: Paca VM artifact carrying VHDX and VM metadata.
- Paca must not pretend a VM artifact is a Docker-runnable container image.

### Build backends

- Linux rootfs: avoid reimplementing BuildKit. Either run the steps in a Linux
  builder/guest and capture the rootfs, or provide a separate Dockerfile
  adapter that delegates to BuildKit and imports the OCI result.
- macOS disk: reuse `create` -> `exec`/`cp` -> clean shutdown -> `image commit`.
- Windows disk: same lifecycle over HCS once S3 lands.
- The builder interface should be `Plan` -> execute steps -> produce artifact;
  the planner owns capability checks.

### Reproducibility and security

- `from.image` should be digest-pinned; tags are allowed only with an explicit
  development flag and a warning.
- Record the resolved base, builder version, context digest and output digest.
- Add a `Pacafile.lock` once base resolution is stable.
- Secrets are step-scoped, never written to the output image, and never logged.
- Builds default to an isolated guest; network access is explicit.
- No arbitrary host commands in a Pacafile.

### CLI

```sh
paca build -f Pacafile
paca build -f Pacafile --check
paca build -f Pacafile --print-plan
paca build -f Pacafile -t ghcr.io/acme/ci-macos:latest
paca build -f Pacafile --push
paca build -f Pacafile --no-cache
paca build -f Pacafile --secret id=token,env=TOKEN
```

`--print-plan` must show the resolved base, backend, steps and output before a
VM starts.

## Milestones

- [ ] **P0: schema and planner.** Pacafile parser, strict validation, YAML
  schema, `--check`, `--print-plan`, capability matrix, docs and examples.
  Update `docs/scope.md` and README to replace the builder non-goal.
- [ ] **P1: Linux rootfs builder.** Build a Linux image from a Pacafile with
  `run`, `copy`, env/cwd/user and secrets; run it through `paca run`. Decide
  whether Linux delegates to BuildKit for the rootfs or uses a Paca guest.
- [ ] **P2: macOS disk builder.** Build from a prepared base with `run`, `copy`,
  reboot, secrets and caches; commit disk/NVRAM; boot with `paca run`. Make the
  base-image preparation requirement explicit in the planner.
- [ ] **P3: Windows disk builder.** Build a VHDX image over HCS once S3 is
  available; same step vocabulary and capability checks.
- [ ] **P4: reproducibility and provenance.** Digest-pinned bases, lockfile,
  output annotations, secret cleanup tests, build logs.
- [ ] **P5: caching.** Optional step-level cache for Linux layers and VM disk
  snapshots. Do not promise Docker layer-cache semantics.
- [ ] **P6: Dockerfile adapter (Linux only).** Separate command or import path
  that delegates to BuildKit; not part of the Pacafile schema.

## Acceptance criteria

- `paca build -f Pacafile --check` accepts a valid Linux and macOS definition
  and rejects OS-incompatible steps before boot.
- A Linux Pacafile builds an image that `paca run` boots and executes.
- A macOS Pacafile builds a prepared image that `paca run` boots and executes.
- A Windows Pacafile is rejected until the HCS builder exists, with a clear
  error.
- Secrets used during build are absent from the output image.
- `--print-plan`, `--no-cache` and `--push` behave as documented.
- The repository contains a Pacafile reference, at least one working example,
  and updated scope/README text.
- Nothing in this work reintroduces the retired Swift runtime or Tart as a
  build dependency.

## Open questions

- One target per file or a `targets:` matrix? Start with one and revisit after
  P2.
- For macOS, is Tart media type compatibility the default output, or a Paca VM
  artifact with an optional Tart profile?
- Does Linux need a `paca image commit` path, or does the rootfs builder produce
  the OCI image directly?
- Should the Dockerfile adapter be `paca build -f Dockerfile` or a separate
  `paca import` command?
- What is a cache key for a disk snapshot, and what is the storage cost policy?
- Which parts of `image.config` are meaningful for VM outputs, and which are
  only defaults for agent commands?
- Do build steps need a `when` condition, or should users use separate targets
  and CI matrix jobs?
- Where do build logs and provenance live before the Vole LFS backend work is
  ready?

## Non-goals

- A universal Dockerfile implementation with BuildKit-compatible semantics.
- Reimplementing BuildKit for Linux rootfs builds.
- Emulating one guest OS's shell, paths or signals in another.
- GUI guests, nested virtualization, or cross-building macOS off Apple
  hardware.
- Building macOS/Windows base images from installers in this issue; `from`
  expects a prepared base.
- Multi-host scheduling or a Kubernetes CRI.
- Registry/Vole storage design; Pacafile only produces the image.
- Replacing the OCI distribution path.

## Related

- #6 (macOS OCI runtime)
- #16 (distribution polish)
- #25 (replace Tart with Paca as Vole's macOS backend)
- `docs/scope.md`, `docs/oci-contract.md`, `docs/tart-parity.md`

## Progress log

- Tracking issue created from the Pacafile design discussion. No implementation
  has started.
