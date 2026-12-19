# Benchmarks

The performance contract is the budget in
[docs/scope.md](../docs/scope.md). Current measurements live with the path they
describe:

- Linux KVM boot, exec, density and large writes:
  [docs/spikes/linux-kvm.md](../docs/spikes/linux-kvm.md)
- macOS Go/VZ boot and host checks:
  [docs/spikes/vz.md](../docs/spikes/vz.md)
- macOS snapshot restore latency: [snapshot/restore.sh](snapshot/restore.sh);
  run it on Apple silicon and record the measured p50/p95 in
  [bench/snapshot/README.md](snapshot/README.md).

A Go benchmark harness that runs the budget on a pinned host and fails
regressions is still to be added. The macOS entitlements file moved to
`packaging/macos.entitlements`; the VZ release build uses it for ad-hoc signing.
