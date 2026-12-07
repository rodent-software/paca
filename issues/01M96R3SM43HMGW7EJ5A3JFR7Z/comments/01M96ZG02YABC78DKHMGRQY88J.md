---
author: keenan
created: 2026-12-07T00:47:08Z
reply_to: ""
---
Build provenance is now recorded.

- Commit: `dd52abe` — "Record build provenance in locks and output manifests"
- `origin/main` is now `dd52abe`

`Pacafile.lock` now contains:

```yaml
apiVersion: paca.dev/v1alpha1
base: sha256:...
output: sha256:...
builder: linux-rootfs
builderVersion: linux-v1
context: sha256:...
builtAt: "..."
```

Output manifests carry the matching annotations:

- `org.paca.pacafile`
- `org.paca.base`
- `org.paca.builder`
- `org.paca.builder-version`
- `org.paca.context` when a context is used

The context digest excludes the Pacafile lockfile, so writing the lock cannot
change the next build's digest. Builds with no declared context and only
absolute copy sources omit the context field.

Also fixed a reproducibility gap found while testing this: output agent
markers no longer include the volatile `installedAt` timestamp, so repeated
cached builds produce the same output digest.

Verified with two KVM builds using an explicit context and a copy step:

- both builds produced output
  `sha256:8cbf19018e0f35f4f9e49356af524e115be17b2ffbb5fab47b16d1271eb2b5a8`
- both locks recorded the same context digest
- the output booted with `paca run`

`go test ./...`, `go vet ./...` and the embedded-agent build pass.
