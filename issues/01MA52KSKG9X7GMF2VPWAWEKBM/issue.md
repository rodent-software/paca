---
title: "sandbox: Paca-native agent kits, starter images and composition"
state: closed
author: keenan
created: 2026-12-18T17:18:51Z
labels:
  - agent
  - images
  - sandbox
  - strategy
---
## Goal

Define a Paca-native agent kit/profile layer and starter agent images so Paca
can launch coding agents with a ready environment, policy defaults and
credentials without adopting Dockerfiles or OCI artifacts.

Docker Sandboxes' kits package an agent workload, tools, mixins, network rules,
credential declarations, agent instructions and startup behavior. Paca already
has images and Pacafiles but no agent-oriented descriptor or catalog.

## Current state

- Paca images are generic rootfs/disk artifacts built by Pacafile or imported.
- Image config can set env, workdir and a prepared agent, but there is no
  declarative runtime profile for network policy, credential bindings, skills,
  startup command or agent-specific defaults.
- There is no built-in catalog of coding-agent images (Claude Code, Codex,
  OpenCode, etc.) or a standard way to publish/verify one for Paca.
- Paca image references use Paca artifacts and Git+LFS, not OCI registries or
  Docker Hub.

## Work

- Define a small, versioned Paca agent manifest (or clearly documented extension
  to Pacafile/image config) that references a Paca image plus runtime needs:
  - agent entrypoint and default arguments,
  - workspace requirements,
  - network policy defaults (depends on egress-policy issue),
  - credential service declarations (depends on credential-injection issue),
  - optional skills/instructions and persistent cache/volume hints.
- Keep the image itself a Paca artifact; do not make OCI/Dockerfiles a
  prerequisite for agent kits.
- Publish a starter set of reproducible agent images and manifests, with
  provenance/digests recorded in `Pacafile.lock` or equivalent.
- Support composition: agent image + tool add-ons + project instructions,
  without duplicating Paca image layers for every combination.
- Define how `paca run` / `paca create` selects an agent profile and how
  secrets/policy are supplied at creation time rather than baked into images.
- Document migration from Docker Sandboxes kits where practical.

## Acceptance

- A user can pull or build an agent image, run it with a Paca-native profile,
  and get the agent started in the declared workspace with declared defaults.
- At least one agent image is built reproducibly from a Pacafile and pinned by
  digest.
- A profile with a network/credential requirement fails clearly when the
  runtime lacks the feature or the required binding.
- Docs include authoring, publishing, verifying and running an agent kit.

## Open questions

- Should the agent profile be a top-level artifact type or an annotation/profile
  on an existing Paca image?
- How much of the catalog should live in the Paca repo versus a separate
  catalog repository?
- Do we need signed kit manifests, or is digest pinning in a Pacafile lock
  sufficient for the first version?

## Non-goals

- Dockerfile-compatible builds.
- A hosted kit registry or marketplace.
- Baking secrets into agent images.
