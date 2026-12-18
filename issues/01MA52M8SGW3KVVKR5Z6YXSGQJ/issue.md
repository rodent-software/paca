---
title: "sandbox: stable programmatic API and SDK for VM lifecycle and exec"
state: closed
author: keenan
created: 2026-12-18T17:19:07Z
labels:
  - api
  - automation
  - sandbox
  - strategy
---
## Goal

Provide a stable, documented programmatic interface for creating and driving
Paca VMs, so agent hosts, IDEs, CI systems and future UIs can use Paca without
scraping CLI output or embedding race-prone shell commands.

Docker Sandboxes exposes a local daemon with a Go SDK and REST API (currently
experimental) plus a cloud API. Paca has a CLI and a per-run daemon/guest
protocol, but no public application API contract.

## Current state

- Paca's control protocol is internal (`internal/control`, `internal/protocol`)
  and is consumed by the Paca CLI/agent.
- There is no documented Go package, HTTP/Unix-socket API or versioned schema
  for run lifecycle, exec streaming, file transfer, port forwarding, shares,
  policy or secret bindings.
- Automation currently shells out to `paca` or uses Vole-specific integration.
- Long-lived sandbox management differs across backends; Linux KVM has no
  global daemon while macOS/Windows use run daemons and pool bookkeeping.

## Work

- Define the public API surface by use case: create/start/stop/delete, exec
  with streaming stdio and signals, copy/files, shares, port publish, inspect,
  images/builds, events/status, and future policy/secret bindings.
- Decide the transport/model:
  - Go library over existing control protocol, plus a CLI JSON mode, or
  - a local daemon/API (Unix socket on Unix, named pipe on Windows) with a
    versioned HTTP or RPC schema, or
  - both, with the library as the core and a thin daemon wrapper.
- Define authentication/authorization for local sockets and Windows named pipes,
  especially when multiple users or root are present.
- Define compatibility/versioning rules and an explicit stability level.
- Provide a Go SDK first (Paca is Go) with runnable examples, then consider
  language-neutral bindings/OpenAPI if needed.
- Ensure streaming output, exit status, cancellation and cleanup semantics are
  identical to the CLI and covered by tests on all backends.

## Acceptance

- A Go program can create a VM, run a command with streamed output, copy a
  file, stop and remove it using only the documented API.
- The same operations work across available backends and return structured
  errors.
- API/version compatibility rules are documented.
- CLI uses the same API surface where practical, avoiding two behavior paths.
- No credentials or host paths leak across an untrusted guest boundary.

## Open questions

- Is a long-lived user daemon acceptable on all platforms, or should each CLI
  invocation continue to use per-run daemons?
- Should the first public API be Go-first or REST-first?
- How should API callers manage warm-pool claims and port reservations?

## Non-goals

- A hosted cloud API or multi-tenant control plane in this issue.
- A web UI.
