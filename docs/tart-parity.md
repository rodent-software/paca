# Replacing Tart

> **Image compatibility is retired.** Paca no longer reads or writes Tart/OCI
> media types. This document records the behavioural parity target for Vole's
> macOS jobs; the image pipeline must use Paca artifacts.

Paca exists so Vole can ship a macOS job backend. Since
[scope.md](scope.md) the product is broader — microVMs at container speed for
macOS, Windows and Linux guests — but the macOS column and this requirement are
unchanged: Vole cannot depend on Tart, so Paca must behave like a Tart-backed
Vole on Vole's path.

macOS stays a disk-VM path even under the microVM scope. It has no shared-kernel
fast path, so its container-speed story is snapshot restore, not a smaller
guest.

Tart is the substrate Vole used for its first macOS work, and it is the
behaviour this project is measured against, but Vole cannot depend on it.

## Why not Tart

Tart moved from `cirruslabs/tart` to `openai/tart` and is licensed under the
Functional Source License, FSL-1.1-ALv2. Internal use is permitted: the licence
grants a Permitted Purpose for "any purpose other than a Competing Use", and a
Competing Use is making the software available to others in a commercial product
or service that "substitutes for the Software" or "offers the same or
substantially similar functionality". A forge that ships a macOS runner is that
product. The conversion to Apache-2.0 on the second anniversary does not help a
release made today.

So the requirement is not "a better Tart". It is a macOS VM runtime that Vole can
depend on, ship and modify, and that behaves like a Tart-backed Vole on the path
a workflow takes.

## What parity means

Parity is measured on Vole's contract, not on Tart's CLI:

- a workflow that works on a Tart-backed Vole runner works on a Paca-backed one,
  except where macOS cannot express the feature — and then Vole refuses the job
  before it starts, rather than running it with less;
- one job is one prepared macOS guest, cloned from a digest-pinned image, with
  the checkout, cache, event data and secrets in it;
- steps, environment, working directory, user, timeouts, cancellation, logs,
  exit status, artifacts and pages behave as they do in the container backends;
- a killed runner leaves nothing behind that the next one cannot reclaim;
- the runner's own disk stays bounded.

Tart's flag names, its Linux guests and its CLI surface are not part of the
contract. Neither is the OCI runtime-spec surface in
[runtime-spec.md](runtime-spec.md): Vole's seam is `ci/execute.Executor`, so the
runc verbs are a compatibility extra and are not extended for Vole.

## Where it stands

| Vole needs | Today | Target |
|---|---|---|
| Load and save Paca artifacts by digest | local and Git + LFS stores work through the Paca CLI | keep |
| Prepared base image, clone and boot per job | yes | keep |
| Headless boot, agent over vsock (no SSH, no DHCP) | yes | keep |
| Exec: env, cwd, user, stdin, stdout/stderr, exit status, timeout, signals | yes: R2 | keep |
| Copy a tree in and results out over the agent | yes: `paca cp`, R3 | keep |
| Optional virtiofs share for large sequential trees | yes: `--share` | opt-in, never the job tree |
| Per-run identity, `ps`, orphan `gc` | yes | keep |
| Cancel a run that is booting or wedged | yes: `paca stop` cancels boot, `rm --force` for a wedged host | keep |
| Artifacts from the host checkout after steps | yes, via the workspace share | copy-out, so the share can go |
| Secrets in a step | yes, sourced by Vole in the guest | keep |
| `network: none` really has no network | yes: no network device | keep |
| `image:` as a Paca reference in `Prepare` | local Paca references work; Paca CLI remote pull works, but Vole's `Prepare` still needs wiring | resolve from the Git + LFS store |
| `image-file:` for a VM job | yes: `from`/`env`/`run` builds a VM snapshot | keep |
| Memory and CPU as an advertised bound | yes: VM settings, validated against the host, `Limits` true | keep |
| Keychain and signing identities | partial: temporary-keychain helper and secret contract; no real identity on this host | finish with a Developer ID and notarization evidence (#74) |
| Reclaim image and VM disk by age | yes: `paca image prune --images --age`, wired to `Executor.Prune` | keep |
| Save and restore a guest | yes: `paca snapshot create` pauses VZ, saves machine state and clones disk/NVRAM; `--snapshot` restores it and corrects the guest clock | keep |

The rows are the macOS parity requirements. Snapshot restore is now exposed;
the remaining gap is live Apple silicon benchmark evidence and real signing
(#74).

## The image format is Paca-native

Paca no longer reads or writes Tart media types or OCI manifests. Existing
`tahoe-base` and `tahoe-xcode` images must be imported as Paca artifacts or
rebuilt from an IPSW/local disk. #63 tracks the base-image path and the removal
of the OCI image pipeline.

## How it is measured

The performance contract is the microVM budget in [scope.md](scope.md). Current
boot numbers are in the [Go/VZ spike](spikes/vz.md); a head-to-head Tart/Paca
workflow measurement and a Go benchmark harness are still to be added. The
metric that decides this project is jobs per hour per host at the two-VM cap,
not time-to-ready in isolation. The numbers to record for a parity claim:

- time from lease to first step, at one and two concurrent VMs;
- jobs per hour per host for a real workflow (checkout, `xcodebuild test`,
  sign, artifact);
- pull time and local disk for a 30–60 GB macOS image;
- clone bytes added per job;
- copy-in and artifact-copy-out throughput on a 50 000-file tree, against the
  virtiofs share that it replaces;
- host overhead per VM at idle.

There is no head-to-head Tart/Paca run yet. Paca's boot-to-exit number is not
comparable to a cold `clone + boot + exec` baseline until both are measured by
the same harness on the same image; that comparison remains a milestone, not a
claim in the README.
