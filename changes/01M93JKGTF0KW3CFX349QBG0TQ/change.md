---
title: "Paca docs: copy-in is the job-tree default"
state: closed
author: keenan
base: feat/macos-signing
head: 83e98d1784ae6835c1eabe4ca815744b8feddf0d
head_ref: docs/copy-in-default
created: 2026-12-05T17:04:09Z
---
Phase 6 documentation: the Vole Paca backend now copies the checkout in and
returns it before artifacts, instead of mounting the workspace as a live
virtiofs share. The parity table and integration note describe that path and
keep `--share` as the opt-in for large sequential trees.

The Vole half is #441. This is docs only and stacked on #46.

Refs 01M91ZJAAXB3VHECX9TZVR21G9.
