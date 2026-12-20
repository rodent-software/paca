---
title: "Tracking: open-source Docker Sandboxes replacement positioning and gaps"
state: closed
author: keenan
created: 2026-12-18T17:19:28Z
labels:
  - sandbox
  - strategy
  - tracking
---
## Goal

Evaluate and, if worthwhile, build the capabilities needed to position Paca as
an **open-source local replacement for Docker Sandboxes (`sbx`)** for coding
agents, while preserving Paca's existing strengths: self-hosted execution,
Apache-2.0 licensing, Paca artifacts and multi-OS guests (macOS and Windows,
not just Linux).

This is a tracking issue, not a claim that Paca should become Docker Sandboxes.
The point is to make the strategic gaps explicit, sequence the work and record
the decisions that determine whether the positioning is credible.

## Positioning thesis

Docker Sandboxes is a commercial product around a VM runtime: microVM per agent,
private in-guest Docker Engine, host-side egress/credential controls, agent
kits, MCP, managed inference, local/cloud handoff and organization governance.

Paca already has pieces Docker Sandboxes lacks: an open-source direct-KVM VMM,
macOS and Windows guests, Paca-native content-addressed artifacts, Pacafiles,
warm pools on macOS/HCS, Windows snapshot restore, and no account/telemetry
dependency.

A credible open-source alternative would need to close the **agent-security and
developer-workflow** gaps first, not merely match Docker's CLI.

## Gap issues

### Security substrate — highest priority

- #193 — host-enforced egress network policy and audit proxy
- #194 — host-side secret store and credential injection
- #195 — agent-safe workspace modes (read-only source and private checkout)
- #200 — layered policy configuration, audit trail and self-hosted governance

These four are the minimum for running untrusted agents responsibly: control the
network, keep credentials off the guest filesystem, protect the host checkout
and make policy decisions auditable.

### Agent experience

- #196 — Paca-native agent kits, starter images and composition
- #197 — host-side MCP gateway with per-sandbox tool scoping

Kits let users launch Claude Code/Codex/other agents with repeatable defaults
and declarative requirements; MCP closes a major tool-integration gap. Both
should build on the security substrate rather than bypass it.

### Platform and compatibility decisions

- #198 — decide OCI and in-guest Docker compatibility for agent use cases
- #199 — stable programmatic API and SDK for VM lifecycle and exec
- #201 — evaluate remote execution and filesystem handoff between hosts

#198 is the biggest strategic fork: Docker Sandboxes' private Docker Engine is
a major developer-adoption feature, but supporting OCI/Docker runs against
Paca's current explicit non-goals. #199 is needed for agent hosts, IDEs and CI
integrations. #201 is lower priority if Paca remains local-first and Vole owns
remote/CI scheduling.

## Suggested sequencing

1. **Decide the wedge.** Confirm the target user is an agent user who values
   open source/self-hosting and/or macOS/Windows guests, not a drop-in Docker
   CLI replacement. Land #198's decision before building compatibility work.
2. **Build the security substrate.** #193, #194, #195 and #200 can share a
   common host policy/proxy layer; design them together.
3. **Add the agent layer.** #196 and #197 depend on policy, credential and
   workspace contracts.
4. **Expose the platform.** #199 for programmatic consumers; #201 only if
   remote execution is actually in scope.

## Success criteria

- A user can run a coding agent in a Paca Linux guest with default-deny egress,
  host-injected credentials, an isolated workspace and an inspectable audit
  trail.
- The same workflow works on macOS VZ and Windows HCS where the guest OS is
  supported, without weakening the VM boundary.
- Agent kits/images are reproducible Paca artifacts with pinned digests, not
  Dockerfile/OCI dependencies.
- The docs explain clearly what Paca replaces (agent sandbox runtime/controls)
  and what it deliberately does not replace (hosted cloud, managed inference,
  Docker ecosystem unless #198 decides otherwise).

## Explicit non-goals for this tracking effort

- A hosted cloud service, account system or mandatory telemetry.
- A Docker Desktop or Docker Engine replacement.
- Copying Docker Sandboxes' proprietary implementation or assets.
- Promising drop-in `sbx`/`docker` CLI compatibility before #198 and #199 are
  decided.

## Open questions

- Should the positioning be "open-source local Docker Sandboxes alternative"
  or narrower: "open-source multi-OS microVM runtime for agents and CI"?
- Which two of the gap issues are required for an MVP, and which are later
  roadmap items?
- Does Paca need an opinionated agent UX (built-in agent names, web/interactive
  console, managed inference), or should that remain in Vole/third-party tools?
