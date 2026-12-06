# Benchmarks

The performance contract is the budget in
[docs/scope.md](../docs/scope.md). Current measurements live with the path they
describe:

- Linux KVM boot, exec, density and large writes:
  [docs/spikes/linux-kvm.md](../docs/spikes/linux-kvm.md)
- macOS Go/VZ boot and host checks:
  [docs/spikes/vz.md](../docs/spikes/vz.md)

A Go benchmark harness that runs the budget on a pinned host and fails
regressions is still to be added. `paca.entitlements` remains here because the
macOS VZ build and spike use it for ad-hoc signing.
