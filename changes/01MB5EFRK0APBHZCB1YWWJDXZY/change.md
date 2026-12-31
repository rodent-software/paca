---
title: "Trigger the agent on submitted reviews requesting changes"
state: merged
author: keenan
base: main
head: 23a63a503f428424747c827255a4f6d14bfc8d64
head_ref: feat/review-trigger
created: 2026-12-31T07:02:04Z
merged_base: 75ce6ea592a4bc9707ffda3c4fca7f8806675620
merged_head: 23a63a503f428424747c827255a4f6d14bfc8d64
merged_by: keenan
merged_at: 2026-12-31T07:02:34Z
---
Wake the reviewer/coder agent from the new change-request-review trigger when a submitted review requests changes, instead of relying on per-finding comment triggers or review summary mentions.
