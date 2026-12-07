# Benchmarks

The performance contract is the budget in
[docs/scope.md](../docs/scope.md). Current measurements live with the path they
describe:

- Linux KVM boot, exec, density and large writes:
  [docs/spikes/linux-kvm.md](../docs/spikes/linux-kvm.md)
- macOS Go/VZ boot and host checks:
  [docs/spikes/vz.md](../docs/spikes/vz.md)
- macOS warm-pool checkout latency: [pool/checkout.sh](pool/checkout.sh); the
  measured p50/p95 is recorded in
  [docs/vole-macos.md](../docs/vole-macos.md)

A Go benchmark harness that runs the budget on a pinned host and fails
regressions is still to be added. The macOS entitlements file moved to
`packaging/macos.entitlements`; the VZ release build uses it for ad-hoc signing.
