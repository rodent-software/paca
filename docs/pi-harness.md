# Try the Pi coding agent

The `pi-harness` images are prebuilt Debian bookworm root filesystems with
Node.js, npm, Git, and the [Pi coding agent](https://pi.dev) installed. Pull one
to try Pi in a Paca VM without building an image first.

## Pull the image

On x86-64 Linux, an Intel Mac, or Windows:

```sh
paca image pull \
  'ssh://git@rodent.software/paca.git/images/pi-harness:1.10.0-node24-bookworm-amd64' \
  --name pi-harness
```

On an Apple silicon Mac, or arm64 Linux (experimental KVM host):

```sh
paca image pull \
  'ssh://git@rodent.software/paca.git/images/pi-harness:1.10.0-node24-bookworm-arm64' \
  --name pi-harness
```

The images are also listed with their pinned manifest digests in the
[image catalog](https://rodent.software/paca/blob/main/images/README.md). To
pin a digest, put it after `@` in the locator, for example
`.../pi-harness@sha256:f0d7d6a5d49f38309a8cf2b9011923b217bed7ccf78a0eed4245b5fadf8af392`.

Check the installed versions without network access:

```sh
paca run pi-harness --network none -- pi --version
```

The guest prints `1.10.0`.

## Run a task

Pi needs a model provider credential. Pass an API key for your provider as a
guest environment variable. This one-shot run asks Pi to reply without editing
files:

```sh
paca run pi-harness --network nat --cwd /workspace \
  --env ANTHROPIC_API_KEY="$ANTHROPIC_API_KEY" \
  -- pi -p "Reply with one sentence describing your environment."
```

Pi supports other providers and their environment variables, such as
`OPENAI_API_KEY`, `GEMINI_API_KEY`, and `DEEPSEEK_API_KEY`; use `pi --help` and
the [Pi documentation](https://pi.dev) for model selection. Paca pipes standard
input and output to guest commands, so use Pi's print, JSON, or RPC modes rather
than its terminal UI. Credentials are not baked into the image.

To work on a host repository, start a named VM and share the checkout. The
guest sees it at `/workspace`:

```sh
paca create pi-harness --name pi-vm --network nat \
  --share "$PWD:work:/workspace"
paca exec pi-vm --cwd /workspace \
  --env ANTHROPIC_API_KEY="$ANTHROPIC_API_KEY" \
  -- pi -p "Find and fix the failing test"
paca rm pi-vm
```

The share is writable, so Pi can modify the host checkout. Share a copy, make
the share read-only with `:ro`, or use [secrets](secrets.md) and
[copies](vm-files.md) when the agent should not write directly to the host.
Remove the VM when you are done; `paca run` also discards disposable VMs
automatically.

## Restrict network access

The image has no embedded egress policy. `--network nat` alone allows the guest
to reach anything the host can route. Add a host-enforced policy when the agent
should only reach specific destinations:

```sh
paca create pi-harness --name pi-vm --network nat --policy closed \
  --share "$PWD:work:/workspace"
```

Add another `--policy ./allow-model.yaml` layer to allow your provider's
address if the task needs the network. Policy rules match IP addresses or CIDR
prefixes, ports, and protocols, not DNS names or URLs. Resolve your model
provider's endpoint to an address and allow TCP port 443 for it in the policy
file. See [Egress network policy](network-policy.md) for the rule format, and
use `paca network log pi-vm` to inspect blocked connections.

## What is inside

- Debian bookworm (`linux/amd64` or `linux/arm64`)
- Node.js 24.24.0 and npm 11.21.3
- Pi 1.10.0 from the pinned `@earendil-works/pi-coding-agent` package
- Git 2.39.5
- A writable `/workspace` directory for tasks and shared checkouts

The recipes and pinned digests are in
[`images/`](https://rodent.software/paca/blob/main/images/README.md). Build a
matching-architecture recipe with a remote target, for example
`paca build -f images/pi-harness-1.10.0-node24-bookworm-amd64.Pacafile -t paca://rodent.software/paca/images/pi-harness:1.10.0-node24-bookworm-amd64 --push`;
`--push` needs a remote `-t`. The Pacafiles require the published Debian base in
the local artifact store and network access for the Node.js and npm downloads.
