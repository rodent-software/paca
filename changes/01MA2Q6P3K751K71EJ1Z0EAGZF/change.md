---
title: "docs: add a guide for building base images"
state: merged
author: keenan
base: main
head: dcac84546bbfed393a75cdb1dd0e716c4037b119
head_ref: docs/build-base-images
created: 2026-12-17T19:20:58Z
merged_base: f14df6156aac5988005436eabba6b1bcd8cd042a
merged_head: d9acbc5dfa64db5a4a96f2911fdae14a42231571
merged_by: keenan
merged_at: 2026-12-17T19:23:14Z
---
Add a Build base images guide to the MkDocs site under Work with images. It covers preparing a Linux rootfs, importing it with --rootfs or --rootfs-tar, installing the guest agent, checking and publishing the image, rebuilding the published Alpine/Debian/Go base images with scripts/build-base-images.sh, and failure cases.

Also adds the nav entry and replaces the duplicate import snippet in docs/images.md with a link to the new guide.
