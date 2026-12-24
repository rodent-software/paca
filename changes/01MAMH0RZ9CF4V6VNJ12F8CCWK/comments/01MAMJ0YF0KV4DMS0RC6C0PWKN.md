---
author: keenan
created: 2026-12-24T17:36:47Z
reply_to: ""
---
Also restored Linux guest builds on macOS VZ: pacafile.Resolve now accepts a host-architecture Linux guest on darwin, and executeLinuxBuildDarwin builds it with the existing VZ runtime. Without this, removing Vole's manual build path would leave macOS runners unable to build Linux PacaFiles.
