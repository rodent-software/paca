# Signing inside a Paca macOS job

A macOS job signs inside the guest, never on the runner host. The identity is
delivered as Vole secrets, imported into a temporary keychain, used by
`codesign`, and deleted with the VM.

## Secret contract

| Name | Value |
|---|---|
| `MACOS_CERTIFICATE_P12` | base64 of a `.p12` that contains the certificate **and its private key** |
| `MACOS_CERTIFICATE_PASSWORD` | the `.p12` password |
| `MACOS_KEYCHAIN_PASSWORD` | optional; `scripts/sign-macos.sh` generates one when unset |

The `.p12` should be exported with the legacy PKCS#12 algorithms that macOS
`security import` understands:

```sh
openssl pkcs12 -export -legacy -out signing.p12 \
  -inkey signing.key -in signing.crt -certfile DeveloperIDCA.crt \
  -passout pass:"$P12_PASSWORD"
```

Declare the names in the job, not their values:

```yaml
jobs:
  sign:
    image: tahoe-xcode
    platform: macos
    architecture: arm64
    network: none
    secrets: [MACOS_CERTIFICATE_P12, MACOS_CERTIFICATE_PASSWORD]
    steps:
      - run: |
          scripts/sign-macos.sh \
            "Developer ID Application: Example (TEAMID)" \
            dist/Hello.app
```

Vole writes the values to the guest secrets file and every step sources it
before its script. They never appear in a step's argv or in the checkout.
`scripts/sign-macos.sh` is in the checkout, so the workflow needs the repository
whose job runs it; it can also be copied with `paca cp` from the runner.

## What the helper does

`scripts/sign-macos.sh <identity> <file>...`:

1. decodes the `.p12` into a private temporary directory created with a 0077
   umask;
2. creates a temporary keychain with a random or supplied password;
3. imports the identity and unlocks it;
4. runs `security set-key-partition-list`, which is what allows a non-interactive
   `codesign` to use the private key;
5. signs each file with `--options runtime` and a timestamp;
6. deletes the keychain, certificate and temporary directory on every exit path,
   and restores the previous keychain search list.

The login keychain is not modified. The job's VM is deleted after the run, so
the identity does not outlive the step. The helper never writes the identity or
its password into the job tree, the cache or an output image. A step that
captures standard output from `security` itself is the only way to log a
fingerprint; Paca does not log secret values.

If the identity is missing, expired or not usable by `codesign`, the step fails
with `codesign`'s error and the cleanup trap still runs. A job must not fall back
to an ad-hoc signature silently.

## Notarization

Notarization needs Apple credentials in addition to the signing key. Pass them
as separate secrets (for example `APPLE_ID`, `APPLE_TEAM_ID` and
`APPLE_APP_PASSWORD`) and run `notarytool` in the same job. They are not used by
`scripts/sign-macos.sh` and have no default.

## Verification status

- The temporary-keychain path was exercised in a `tahoe-base` guest: a legacy
  PKCS#12 imported one identity, `set-key-partition-list` succeeded, and the
  keychain and temporary files were removed on exit.
- This host has no Apple code-signing identity, and a self-signed certificate
  cannot be trusted non-interactively, so a real signed/notarized artifact is
  still blocked on a Developer ID certificate and Apple notarization
  credentials. Running `security find-identity -v -p codesigning` on this host
  reports zero identities.
- The artifact and identity-source evidence for a real run belongs in #74.
