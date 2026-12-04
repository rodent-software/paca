import Foundation
import PacaSupport

/// M0 viability probes. These answer scope questions; they are not product
/// code and are allowed to be crude.
public enum Probes {
  public static let mebibyte = 1_048_576.0

  // MARK: - Probe A: state save/restore and staleness

  public static func stateRestore(_ recorder: Recorder, _ options: BenchOptions) throws {
    let name = Bench.cloneName("probe-a")
    var process: Process?
    defer { Tart.destroy(name, process: process) }

    try Tart.clone(options.base, to: name)
    try Tart.configure(
      name: name, memoryMB: options.guestMemoryMB ?? 8192, cpu: options.guestCPU ?? 4)

    // One boot to produce the snapshot, with warmup work so caches are hot.
    let firstStart = Monotonic.now()
    process = try Tart.start(
      name: name, extraArguments: ["--suspendable"],
      log: recorder.rawDirectory.appendingPathComponent("probe-a-boot.log"))
    _ = try Tart.waitUntilReady(name: name, since: firstStart)
    Bench.captureGuestOS(recorder, name: name)
    for _ in 0..<3 {
      _ = try Tart.exec(name, ["/usr/bin/true"], timeout: 30)
    }
    Thread.sleep(forTimeInterval: 5)

    let baseline = try stalenessSnapshot(name)
    recorder.note("probe A baseline: \(baseline.description)")

    let snapshotSeconds = try Tart.suspend(name)
    let snapshotBytes = fileLength(Tart.stateFile(name))
    recorder.recordSingle(
      metric: "PROBE_A.snapshot", driver: "tart", workload: "suspend",
      value: snapshotSeconds, unit: "s", note: "tart suspend (pause + saveMachineState)")
    recorder.recordSingle(
      metric: "PROBE_A.state_bytes", driver: "tart", workload: "state.vzvmsave",
      value: Double(snapshotBytes), unit: "B")
    print("probe A: snapshot \(Format.number(snapshotSeconds))s, "
      + "\(Format.bytes(Double(snapshotBytes)))")

    var restores: [Double] = []
    var execs: [Double] = []
    var clockSkew: [Double] = []
    var hostnameDrift = 0
    var failures: [String] = []

    for cycle in 1...options.samples {
      let t0 = Monotonic.now()
      do {
        process = try Tart.start(
          name: name, extraArguments: ["--suspendable"],
          log: recorder.rawDirectory.appendingPathComponent("probe-a-restore-\(cycle).log"))
        let restored = try Tart.waitUntilReady(name: name, since: t0, timeout: 300)
        restores.append(restored)

        let (execResult, execSeconds) = try Monotonic.measure {
          try Tart.exec(name, ["/usr/bin/true"], timeout: 30)
        }
        guard execResult.succeeded else { throw HostError.commandFailed(execResult) }
        execs.append(execSeconds)

        let after = try stalenessSnapshot(name)
        clockSkew.append(after.epoch - after.hostEpoch)
        if after.hostname != baseline.hostname { hostnameDrift += 1 }
        if cycle == 1 {
          recorder.note("probe A after first restore: \(after.description)")
        }

        _ = try Tart.suspend(name)
        print("probe A cycle \(cycle): restore \(Format.number(restored))s, "
          + "clock skew \(Format.number(after.epoch - after.hostEpoch))s")
      } catch {
        failures.append("cycle \(cycle): \(error)")
        recorder.note("probe A cycle \(cycle) failed: \(error)")
        // Recover: if the VM is in an unknown state, recreate the snapshot from
        // a clean boot so the remaining cycles still produce samples.
        Tart.destroy(name, process: process)
        process = nil
        do {
          try Tart.clone(options.base, to: name)
          try Tart.configure(
            name: name, memoryMB: options.guestMemoryMB ?? 8192, cpu: options.guestCPU ?? 4)
          let restart = Monotonic.now()
          process = try Tart.start(
            name: name, extraArguments: ["--suspendable"],
            log: recorder.rawDirectory.appendingPathComponent("probe-a-recover-\(cycle).log"))
          _ = try Tart.waitUntilReady(name: name, since: restart)
          _ = try Tart.suspend(name)
        } catch {
          recorder.note("probe A could not recover after cycle \(cycle): \(error)")
          break
        }
      }
    }

    recorder.record(
      metric: "PROBE_A.restore", driver: "tart", workload: "restore+run+/usr/bin/true",
      samples: restores, unit: "s",
      note: "restoreMachineStateFrom + resume until guest agent answers; tart CLI process included")
    recorder.record(
      metric: "PROBE_A.exec", driver: "tart", workload: "/usr/bin/true", samples: execs, unit: "s",
      note: "first exec immediately after restore")
    recorder.record(
      metric: "PROBE_A.clock_skew", driver: "tart", workload: "date +%s",
      samples: clockSkew, unit: "s", note: "guest epoch minus host epoch after restore")
    if hostnameDrift > 0 {
      recorder.note("probe A: guest hostname changed in \(hostnameDrift)/\(restores.count) restores")
    }
    if !failures.isEmpty {
      recorder.note("probe A failures: " + failures.joined(separator: " | "))
    }
  }

  struct StalenessSnapshot {
    var hostname: String
    var epoch: Double
    var hostEpoch: Double
    var boottime: String
    var keychain: String
    var dns: String

    var description: String {
      "hostname=\(hostname) clock_skew=\(String(format: "%.3f", epoch - hostEpoch))s "
        + "boottime=\(boottime) dns=\(dns) keychain=\(keychain)"
    }
  }

  static func stalenessSnapshot(_ name: String) throws -> StalenessSnapshot {
    let hostEpoch = Date().timeIntervalSince1970
    func shell(_ command: String) throws -> String {
      let result = try Tart.exec(name, ["/bin/sh", "-c", command], timeout: 30)
      return result.stdout.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    let hostname = try shell("hostname")
    let epochString = try shell(
      "python3 -c 'import time;print(\"%.6f\"%time.time())' 2>/dev/null || date +%s")
    let epoch = Double(epochString) ?? 0
    let boottime = try shell("sysctl -n kern.boottime")
    let keychain = try shell("security show-keychain-info 2>&1 | head -1")
    let dns = try shell(
      "dscacheutil -q host -a name localhost 2>/dev/null | head -3 | tr '\\n' ' '")
    return StalenessSnapshot(
      hostname: hostname, epoch: epoch, hostEpoch: hostEpoch, boottime: boottime,
      keychain: keychain, dns: dns)
  }

  static func fileLength(_ url: URL) -> UInt64 {
    let attributes = try? FileManager.default.attributesOfItem(atPath: url.path)
    return (attributes?[.size] as? NSNumber)?.uint64Value ?? 0
  }

  // MARK: - Probe C: concurrent macOS VM cap

  /// Starts clones one by one until Virtualization.framework refuses more, and
  /// records the number that were running at that point. Apple's macOS license
  /// caps this; the measurement is what matters, not the remembered number.
  public static func macosCap(_ recorder: Recorder, _ options: BenchOptions, attempts: Int = 4) throws {
    var names: [(String, Process)] = []
    var limitFailures: [String] = []
    defer {
      for (name, process) in names { Tart.destroy(name, process: process) }
    }

    var running = 0
    for index in 1...attempts {
      let name = Bench.cloneName("probe-c-\(index)")
      try Tart.clone(options.base, to: name)
      try Tart.configure(name: name, memoryMB: 4096, cpu: 2)
      let process = try Tart.start(
        name: name, log: recorder.rawDirectory.appendingPathComponent("\(name).log"))
      names.append((name, process))
      Thread.sleep(forTimeInterval: 15)
      if try Tart.isRunning(name) {
        running += 1
        print("probe C: \(running) macOS VMs running")
      } else {
        let log = (try? String(
          contentsOf: recorder.rawDirectory.appendingPathComponent("\(name).log"),
          encoding: .utf8)) ?? ""
        limitFailures.append(log.trimmingCharacters(in: .whitespacesAndNewlines))
        print("probe C: VM \(index) refused: \(limitFailures.last ?? "")")
        break
      }
    }

    recorder.recordSingle(
      metric: "PROBE_C.macos_concurrent_vms", driver: "tart", workload: "4 GiB, 2 vCPU each",
      value: Double(running), unit: "count",
      note: "max macOS guests started from one base before VZError.virtualMachineLimitExceeded; "
        + "Linux guests ran 3+ on the same host")
    for failure in limitFailures { recorder.note("probe C refusal: \(failure)") }
  }

  // MARK: - Probe B: headless boot (tart side)

  public static func headless(_ recorder: Recorder, _ options: BenchOptions) throws {
    let cold = try Bench.coldBoot(recorder, options, prefix: "probe-b")
    defer { Tart.destroy(cold.name, process: cold.process) }
    Thread.sleep(forTimeInterval: 10)

    func guest(_ command: String) throws -> String {
      let result = try Tart.exec(cold.name, ["/bin/sh", "-c", command], timeout: 30)
      return result.stdout.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    let windowServerPIDs = try guest("pgrep -x WindowServer || true")
    let windowServerRSS = try guest(
      "ps -Ao rss=,comm= | grep -i '[W]indowServer' | awk '{print $1}' || true")
    let loginwindow = try guest("pgrep -x loginwindow || true")
    let hostRSS = try Bench.hostRSSMiB(pid: cold.process.processIdentifier)

    recorder.recordSingle(
      metric: "PROBE_B.windowserver", driver: "tart", workload: "run --no-graphics",
      value: windowServerPIDs.isEmpty ? 0 : 1, unit: "bool",
      note: "1 = WindowServer running in the guest with tart --no-graphics; pids=\(windowServerPIDs)")
    if let rss = Double(windowServerRSS.split(separator: " ").first ?? "") {
      recorder.recordSingle(
        metric: "PROBE_B.windowserver_rss", driver: "tart", workload: "run --no-graphics",
        value: rss / 1024, unit: "MiB", note: "guest rss of WindowServer")
    }
    recorder.recordSingle(
      metric: "PROBE_B.loginwindow", driver: "tart", workload: "run --no-graphics",
      value: loginwindow.isEmpty ? 0 : 1, unit: "bool", note: "loginwindow pids=\(loginwindow)")
    recorder.recordSingle(
      metric: "PROBE_B.host_rss", driver: "tart", workload: "run --no-graphics",
      value: hostRSS, unit: "MiB", note: "host rss of tart while idle")
    recorder.note(
      "probe B (tart): tart --no-graphics still attaches VZMacGraphicsDeviceConfiguration "
        + "(Sources/tart/VM.swift), so WindowServer presence here is expected. The raw-VZ "
        + "no-graphics variant is probed by `paca bench raw-headless`.")
    print("probe B: WindowServer pids=\(windowServerPIDs) loginwindow pids=\(loginwindow) "
      + "host rss \(Format.number(hostRSS)) MiB")
  }
}
