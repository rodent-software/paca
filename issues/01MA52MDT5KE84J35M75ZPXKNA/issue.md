---
title: "sandbox: layered policy configuration, audit trail and self-hosted governance"
state: closed
author: keenan
created: 2026-12-18T17:19:12Z
labels:
  - policy
  - sandbox
  - security
  - strategy
---
## Goal

Define a local policy configuration and audit model for agent sandboxes:
layered policy (system/user/project/CLI), an audit trail of policy decisions and
VM lifecycle events, and an optional admin-managed policy path, without
requiring a Docker account or hosted service.

Docker Sandboxes has organization governance for network, filesystem and MCP
policies plus audit records; Paca has no account or telemetry layer, which is a
strength, but also no formal policy/audit model for managed deployments.

## Current state

- Paca policy is implicit in CLI flags (`--network`, `--share`, `--publish`,
  `--cpu`, `--memory`).
- There is no config layering or policy engine, no decision log, and no
  documented audit format.
- Vole supplies workflow-level controls for CI, but there is no runtime-level
  policy contract that a host administrator or team can enforce across Paca
  invocations.
- Paca has no hosted account, so governance should remain local/self-hosted and
  opt-in.

## Work

- Define a policy schema that can cover the capabilities introduced by the
  egress-policy, credential-injection, workspace, agent-kit and MCP issues:
  network rules, filesystem/share restrictions, allowed credential bindings,
  MCP server/tool permissions and resource limits.
- Define precedence and layering: command-line flags, project config, user
  config, system/admin config; explicit deny wins; admin policy cannot be
  weakened by a project or CLI flag.
- Define where policy is stored and how it is discovered on Linux, macOS and
  Windows.
- Define an append-only audit record for policy decisions and sandbox lifecycle
  (created/started/stopped/removed), with redaction rules and a stable format
  (JSONL or similar).
- Keep telemetry off by default/absent; any diagnostics upload must be explicit
  and separate from audit.
- Decide how tools such as Vole, IDEs and the future API/SDK pass policy without
  bypassing host enforcement.

## Acceptance

- A host administrator can write a policy that denies a capability for every
  Paca run on that host, and a normal user cannot override it with CLI flags.
- Policy decisions and lifecycle events produce inspectable audit records with
  no secret values or file contents.
- Policy layering and precedence are documented and tested.
- No network call is required to evaluate policy or write local audit logs.
- Existing ungoverned Paca runs keep working with an explicit default policy.

## Open questions

- Should audit logs be written by the CLI, per-run daemons, or a future local
  API service?
- Is a policy file enough, or do managed deployments need signed policy
  bundles/remote policy fetch?
- What is the minimum useful policy for non-agent CI workloads?

## Non-goals

- A hosted governance console or Docker-account-equivalent identity system.
- Organization billing or license enforcement.
- Mandatory telemetry.
