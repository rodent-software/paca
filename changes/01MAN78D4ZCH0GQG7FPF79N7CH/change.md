---
title: "fix: keep release scratch out of workspace and make macOS shares usable"
state: open
author: keenan
base: main
head: 673d35a8ca38270a325ed87fec012c3502c830e2
head_ref: fix/workflows
created: 2026-12-24T23:47:52Z
---
Keep the sparse Linux guest scratch template in a temporary directory outside the checkout so the job tree copy-out cannot expand it to 8 GiB. Give macOS build VMs a longer first-boot timeout and log guest-agent startup progress. Copy macOS shares and secrets through the guest agent instead of virtiofs, which macOS TCC treats as a network volume and denies to a headless agent.
