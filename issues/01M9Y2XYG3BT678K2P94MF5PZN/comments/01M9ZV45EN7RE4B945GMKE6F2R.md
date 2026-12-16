---
author: keenan
created: 2026-12-16T16:31:47Z
reply_to: ""
---
Follow-ups are open as stacked PRs: #152 serves per-share 9P requests concurrently with a worker pool and per-fid locking; #153 raises 9P messages to 256 KiB, trims large read copies, and adds near-limit request tests. Both have green verify CI. All items in this issue are now covered by #151, #152, and #153.
