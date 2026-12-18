---
title: "sandbox: host-side MCP gateway with per-sandbox tool scoping"
state: closed
author: keenan
created: 2026-12-18T17:18:56Z
labels:
  - agent
  - mcp
  - sandbox
  - security
  - strategy
---
## Goal

Provide a host-side MCP gateway for agent sandboxes: scoped MCP servers and
tools per sandbox, credential handling on the host, policy enforcement and
audit, without giving the guest arbitrary host access.

Docker Sandboxes runs an MCP gateway on the host, lets remote or host-launched
stdio servers be registered, and can apply organization MCP policies.

## Current state

- Paca has no MCP support in the CLI, guest agent or runtime.
- A coding agent inside a guest can run its own MCP client/servers inside the
  VM, but there is no shared host gateway, per-sandbox tool scoping, or host
  credential integration.
- A local stdio MCP server launched on the host would sit outside the VM
  boundary, so this needs an explicit trust model rather than an accidental
  bypass.

## Work

- Define an MCP gateway process owned by the host CLI/runtime and reachable from
  the guest over the existing agent transport (or a narrowly forwarded socket).
- Support remote HTTP/SSE MCP servers and host-launched stdio servers packaged
  as OCI images or explicit host commands; keep host-launched servers clearly
  marked as outside the VM boundary.
- Let each sandbox select its own servers/tools; do not leak one sandbox's MCP
  connections or tool list into another.
- Integrate host credential injection and policy for MCP endpoints; log tool
  calls and policy denials with redacted arguments and never log secrets.
- Define protocol/version compatibility, lifecycle (gateway start/stop, server
  failure) and configuration format.
- Document the security boundary: an MCP server running on the host can do
  anything the host user can do, so exposing it to a sandbox is a deliberate
  trust decision.

## Acceptance

- An agent in a sandbox can call an allowlisted MCP tool through the host
  gateway; an unlisted server/tool is denied.
- A sandbox-scoped MCP server is not visible from another sandbox.
- Credentials for an MCP server stay on the host and are not readable in the
  guest.
- Gateway logs show tool calls and denials without leaking secret values.
- Docs include a minimal remote server example and a host stdio server example
  with the trust warning.

## Open questions

- Should the gateway be built into Paca or run as a separate host helper?
- Which transport should the guest use: agent protocol multiplexing, a vsock
  forwarded socket, or a restricted HTTP listener?
- Do we need MCP prompts/resources in the first version or tools only?

## Non-goals

- Hosting a public MCP catalog.
- Running host-launched MCP servers inside the VM boundary.
- MCP support for non-agent workloads unless requested.
