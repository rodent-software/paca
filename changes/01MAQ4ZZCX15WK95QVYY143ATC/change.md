---
title: "build: cache prepared macOS base"
state: merged
author: keenan
base: main
head: 7e019e62ea984daf039cd5a5d16926596ba69eff
head_ref: quality/macos-prepared-base
created: 2026-12-25T17:46:47Z
merged_base: c0917cdb40d90a29bc284b42979f3b13ed2e7501
merged_head: 7e019e62ea984daf039cd5a5d16926596ba69eff
merged_by: keenan
merged_at: 2026-12-25T17:47:35Z
---
Cache a prepared macOS base (installed macOS plus guest agent and admin account) in addition to the installed base.

- Keep the installed macOS base keyed by bootstrap inputs; add a second APFS-cloned prepared base keyed by bootstrap inputs, embedded Darwin agent bytes, and guest password.
- A changed build definition clones the prepared base directly and skips the preparation boot; changing the agent or password clones the cached install and prepares a fresh clone; changing bootstrap reuses installed base per bootstrap.
- Validate cached prepared images require matching disk, NVRAM, identity, and a Darwin agent marker.

Measured on rodent-mini with a minimal scratch macOS definition:
- Cold build with no cache: 5m26s (4m38s Apple installer, 34s prepare, ~15s remaining).
- Second build: 14.8s using the cached prepared macOS base, saving the ~34s preparation boot (the earlier cached-installed-base rebuild was ~49s).
- All branch CI jobs pass, including native macOS tests.
