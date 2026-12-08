---
title: "Publish base images from the Paca repository"
state: merged
author: keenan
base: main
head: 3493d5d15851a599a9fb271b61724f5a1f1ff633
head_ref: base-images
created: 2026-12-08T19:19:56Z
merged_base: c024c3e367b63a93204efdf35a87156c67c27790
merged_head: 3493d5d15851a599a9fb271b61724f5a1f1ff633
merged_by: keenan
merged_at: 2026-12-08T20:59:13Z
---
Move the published Linux base images and their definitions into this repository.

The images are on this repository's `paca` branch, so Vole lists them under **Images** here. The tags and manifest digests are:

| Reference | Platform | Digest |
|---|---|---|
| `alpine:3.22.8-amd64` | linux/amd64 | `sha256:c359e92c5b31e759d4cf5a6183fb4eba5ae1624eeedc07289b94ece2971d06b2` |
| `alpine:3.22.8-arm64` | linux/arm64 | `sha256:f0c6d977af9ed641b272c4750fc2818665c5bff3b6f4d2e14d8a78dae2d69406` |
| `debian:bookworm-amd64` | linux/amd64 | `sha256:5e6535980b526b89e58e1bcb82207cface551d5b324904989303e8ecffdadf0c` |
| `debian:bookworm-arm64` | linux/arm64 | `sha256:b603320fce748ba06040b5844e81bff63b57f03611a1d696413c8d791384d670` |
| `golang:1.27.4-bookworm-amd64` | linux/amd64 | `sha256:fa0aafc74e89bb9effb1de459f0a1c72636b255a30d3522591643f47154ef52a` |
| `golang:1.27.4-bookworm-arm64` | linux/arm64 | `sha256:8e7e81aeef2e4a6c1301bac39dbef8d79b38da9f54d9bfc3fe0d31c28de3f5c6` |

`images/README.md` owns the list. `images/golang-1.27.4-bookworm-amd64.Pacafile` and `...-arm64.Pacafile` are the authoring form of the Go images: they pin the published Debian base, fetch the Go release, verify its checksum, install it under `/usr/local`, and link the binaries. The amd64 image above was built from that Pacafile, and its manifest records the Pacafile and base annotations.

Alpine and Debian cannot be Pacafiles yet: Paca has no OCI import, and a Pacafile needs an existing Paca base. They remain bootstrap imports. `scripts/build-base-images.sh` moves here from Vole and publishes into this repository; it also assembles the arm64 Go image on an amd64 host, where a Pacafile cannot boot an arm64 guest.

`docs/pacafile.md` and the README point at the examples. The Vole change updates the workflow pins and runner config to `ssh://git@rodent.software/paca.git`; a full Vole verify job passed against the new amd64 Go base.

The old `base-images` repository is no longer referenced after the Vole change lands and can be removed once its images are confirmed unused.
