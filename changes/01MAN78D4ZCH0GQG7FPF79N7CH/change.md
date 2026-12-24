---
title: "fix: keep release scratch out of workspace and make macOS shares usable"
state: merged
author: keenan
base: main
head: 673d35a8ca38270a325ed87fec012c3502c830e2
head_ref: fix/workflows
created: 2026-12-24T23:47:52Z
merged_base: 25c31cc06d67911eed9598299759f1c85ffe57e8
merged_head: 673d35a8ca38270a325ed87fec012c3502c830e2
merged_by: keenan
merged_at: 2026-12-24T23:49:23Z
---
Keep the sparse Linux guest scratch template in a temporary directory outside the checkout so the job tree copy-out cannot expand it to 8 GiB. Give macOS build VMs a longer first-boot timeout and log guest-agent startup progress. Copy macOS shares and secrets through the guest agent instead of virtiofs, which macOS TCC treats as a network volume and denies to a headless agent.
