---
title: "Pacafile UX: preflight builds, verify base in --check, and improve init"
state: merged
author: keenan
base: main
head: 1554739b27539f1a93b1dd2f509496ef076d4d5d
head_ref: issue/217-preflight-init
closes:
  - 01MA8ST1BWH6R48Z6TAS4Y9A6R
created: 2026-12-20T04:03:43Z
merged_base: 8d47bc4bd38b5e6dbd0ad7e93a39c03e6784137d
merged_head: e73c18db62032dff19f1bde111d9f315ad6a57f4
merged_by: keenan
merged_at: 2026-12-20T16:22:15Z
---
Resolves #217. Adds shared preflight validation to every builder, validates secret inputs without executing command sources, checks base resolution in --check, and improves paca init with --from, local image selection, platform defaults, and next steps.
