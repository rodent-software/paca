---
author: keenan
created: 2026-12-04T17:22:17Z
reply_to: ""
---
Starting M0. Split into #2 (harness + CSV), #3 (probe B, headless), #4 (probe A,
state restore). Order: harness skeleton, then probes, then baselines in one
committed table.

Pinned host for every row: MacBookPro18,3, Apple M1 Pro (10 cores), 32 GB,
macOS 26.6.2 (25G83), tart 2.42.0, Swift 6.4.2. Guest for baseline work:
`ghcr.io/cirruslabs/macos-tahoe-base` (pulling now).

Nothing will be claimed from a single run: CSV rows carry sample counts and run
conditions, and M0 exits only when two runs agree within stated spread.
