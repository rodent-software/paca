---
title: "cli: consolidate session commands and flag parsing"
state: open
author: keenan
base: agent-dedup
head: 26eb9716a1b423371108fd4c712837e8514ccb41
head_ref: cli-consolidation
created: 2026-12-16T04:43:43Z
---
Stacks on #148.

- add `cmd/paca/session.go` with the shared command dispatcher, capabilities output, image commit, create flag parser, exec, cp, stop, rm, ps, gc, ip, terminal stdin detection, and vmhost parser
- platform files now only keep `parseShare`, `image prepare`, and the platform-specific create flags (`--pool`/`--pool-target`, `--vtpm`, `--snapshot`)
- add small platform hooks for Unix signal forwarding, Windows warm-pool commands/GC cleanup, and daemon invocation

The three platform CLI files drop from ~2,450 lines to ~600 lines while retaining each platform's existing options.

Validation: `go test ./...`, `go vet ./...`, Windows amd64 build/vet, Linux cross-builds, real `/dev/kvm` run smoke, and `paca capabilities --json`.
