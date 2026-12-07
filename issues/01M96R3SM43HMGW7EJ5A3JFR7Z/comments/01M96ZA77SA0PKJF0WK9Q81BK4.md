---
author: keenan
created: 2026-12-07T00:43:59Z
reply_to: ""
---
Pacafile bases are now digest-pinned by default.

- Commit: `0e2b9b1` — "Require digest-pinned Pacafile bases"
- `origin/main` is now `0e2b9b1`

Behavior:

- `spec.from.image` must contain `@sha256:...` for a normal build.
- A tag, bare name or `file://` path is rejected with a message that names
  `--allow-floating`.
- `paca build --allow-floating` permits the mutable base for development,
  prints a warning, and still records the resolved base digest in
  `Pacafile.lock`.
- Output tags and `paca image save`/`pull`/`run` tags are unchanged.
- Added `TestFloatingBasePolicy`; documented the rule in `docs/pacafile.md`
  and README.

Verified:

```sh
paca build -f Pacafile --check                    # rejects :latest
paca build -f Pacafile --check --allow-floating   # warns and accepts
paca build -f Pacafile --check                    # accepts @sha256
```

`go test ./...`, `go vet ./...` and the embedded-agent build pass.
