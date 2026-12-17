# Share images

Use `paca image save` to store an image as an artifact. An artifact contains
the guest configuration and the files needed to reconstruct the image.
`paca image pull` materializes a stored artifact as a local image you can
run. Use `paca image push` to make an image available from a remote store.

## Choose a reference

A reference names the store, image, and tag or digest. For example,
`paca://local/alpine:latest` names a tag in the local store. A tag can
change. A digest identifies a specific manifest and lets another machine
retrieve the same image. Pacafile builds record the resolved base and
output digests in `Pacafile.lock`.

## Save and pull locally

This example stores the Alpine image from the [quickstart](quickstart.md)
and materializes a second local copy named `alpine-copy`.

```sh
paca image save paca-quickstart --to paca://local/alpine:latest
paca image pull paca://local/alpine:latest --name alpine-copy
```

## Configure a remote

Paca stores remote image manifests on the `paca` Git branch and image
data in Git LFS. SSH remotes use the Git LFS SSH protocol by default.
HTTPS remotes use the Git LFS HTTP Batch API. The reference prefix follows
the repository URL, so `ssh://git@rodent.software/paca.git` maps to
`rodent.software/paca`.

### HTTPS remotes

With Git credentials configured for the repository, set its HTTPS URL.

```sh
export PACA_REMOTE=https://github.com/acme/paca-images.git
paca image push paca-quickstart --to paca://github.com/acme/paca-images/images/alpine:latest
```

Reference prefixes are derived from the HTTPS URL the same way as SSH URLs, so
`https://gitlab.com/group/subgroup/paca-images.git` maps to
`gitlab.com/group/subgroup/paca-images`.

For HTTP credentials, `PACA_LFS_TOKEN` and `PACA_LFS_USERNAME` override URL
credentials and `git credential fill`. Host token variables `GITHUB_TOKEN` and
`GITLAB_TOKEN` are used when no Paca token is set. Without a token, Paca falls
back to the configured Git credential helper, which is also what the metadata
branch push uses. Default usernames are `x-access-token` for GitHub hosts,
`oauth2` for GitLab hosts, and `git` otherwise; set `PACA_LFS_USERNAME` when a
forge expects a different username.

If the metadata remote is SSH but the forge should serve LFS over HTTPS, set
`PACA_LFS_TRANSPORT=http`; Paca maps the SSH remote to its HTTPS repository URL
for the LFS API while continuing to use SSH for metadata commits.

Metadata commits are ordinary Git pushes to the `paca` branch, so the token or
Git credentials need write access and branch protection must allow the branch.
Forge storage, bandwidth, and per-object limits also apply.

`paca image push` writes to a configured remote, `paca build --push` pushes its
output, and `paca image pull` uses the local store for `paca://local/`
references and a configured remote otherwise.

### SSH remotes

Set `PACA_REMOTE` to the repository SSH URL. Use `PACA_PREFIX` to override
the derived reference prefix.

```sh
export PACA_REMOTE=ssh://git@forge.example.com/paca/acme.git
paca image push paca-quickstart --to paca://forge.example.com/paca/acme/images/alpine:latest
```

## Configure several repositories

Map reference prefixes in `<home>/remotes.json`.

```json
{
  "remotes": {
    "forge.example.com/paca/base": "ssh://git@forge.example.com/paca/base.git",
    "forge.example.com/paca/acme": "ssh://git@forge.example.com/paca/acme.git"
  }
}
```

The longest matching prefix selects the repository; the remainder is the image
key inside it. `--remote` and `--prefix` override configuration for one command.

## Pull from another host

Configure the same remote on the receiving host, then pull the image by
tag or digest. This example uses the tag published by the SSH example.

```sh
paca image pull paca://forge.example.com/paca/acme/images/alpine:latest --name alpine
```

To reproduce a specific version, replace `:latest` with `@sha256:<digest>`
using the digest printed when the image was pushed.

For the storage layout and media types, see the
[artifact reference](artifacts.md). For command options, use the
[CLI reference](cli.md#images-and-stores).
