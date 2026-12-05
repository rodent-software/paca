---
author: keenan
created: 2026-12-05T01:47:24Z
reply_to: ""
---
CR #21 adds runc-shaped compatibility on top of the contract:

- --root relocates run state (<root>/runs); images/store stay in PACA_HOME or
  --home. All runtime verbs honour it.
- paca list (runc-style) plus --format json for list and ps.
- --debug is accepted and ignored so runc-style callers parse cleanly.

The Python caller now creates/lists/deletes a container under a temporary
--root and verifies the default home is untouched. Tests and the caller pass.

#16 remaining is only distribution work that needs external credentials or
services: private-registry push validation, chunked uploads, index push.
