# Replacing Tart

Paca exists so Vole can ship a macOS job backend. Since
[scope.md](scope.md) the product is broader — microVMs at container speed for
macOS, Windows and Linux guests — but the macOS column and this requirement are
unchanged: Vole cannot depend on Tart, so Paca must behave like a Tart-backed
Vole on Vole's path.

macOS stays a disk-VM path even under the microVM scope. It has no shared-kernel
fast path, so its container-speed story is snapshot restore and a pre-booted
pool, not a smaller guest.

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
[oci-contract.md](oci-contract.md): Vole's seam is `ci/execute.Executor`, so the
runc verbs are a compatibility extra and are not extended for Vole.

## Where it stands

| Vole needs | Today | Target |
|---|---|---|
| Pull and push OCI images by digest | yes: R0/R5, Tart media types | keep |
| Prepared base image, clone and boot per job | yes | keep |
| Headless boot, agent over vsock (no SSH, no DHCP) | yes | keep |
| Exec: env, cwd, user, stdin, stdout/stderr, exit status, timeout, signals | yes: R2 | keep |
| Copy a tree in and results out over the agent | yes: `paca cp`, R3 | keep |
| Optional virtiofs share for large sequential trees | yes: `--share` | opt-in, never the job tree |
| Per-run identity, `ps`, orphan `gc` | yes | keep |
| Cancel a run that is booting or wedged | partial: signal forwarding only | Vole-level cancellation |
| Artifacts from the host checkout after steps | yes, via the workspace share | copy-out, so the share can go |
| Secrets in a step | yes, sourced by Vole in the guest | keep |
| `network: none` really has no network | **no**: every VM gets NAT | omit the network device |
| `image:` as a registry reference in `Prepare` | no: the image must be local | pull in `Prepare` |
| `image-file:` for a VM job | no: refused | define the recipe semantics |
| Memory and CPU as an advertised bound | no: settable at create, not in `Capabilities` | map and advertise `Limits` |
| Keychain and signing identities | no | inject, lock and delete with the VM |
| Reclaim image and VM disk by age | partial: `image prune`; no VM prune | implement `Executor.Prune` |
| Save and restore a guest | no | only if a warm-slot design needs it |

The rows are the macOS parity requirements; the gaps are the remaining S2
work.

## The image format is not the locked part

Paca reads and writes the `application/vnd.cirruslabs.tart.*` media types, so
`ghcr.io/cirruslabs/macos-*` images assemble without a conversion step and a
Paca-built image is pushed in the same layout. That matters for the replacement:
the image ecosystem is the part of Tart that is open, and the runtime is the part
that is licensed. Leaving Tart does not mean rebuilding the Xcode images from an
IPSW; it means keeping them in a format both tools read.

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
