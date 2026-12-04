import Foundation
import PacaBench

@main
struct PacaMain {
  @MainActor
  static func main() async {
    do {
      try await run()
    } catch {
      FileHandle.standardError.write(Data("paca: \(error)\n".utf8))
      exit(1)
    }
  }

  @MainActor
  static func run() async throws {
    var arguments = Arguments(Array(CommandLine.arguments.dropFirst()))

    guard let area = arguments.next() else {
      print(usage)
      return
    }
    guard area == "bench" else {
      if area == "help" || area == "--help" || area == "-h" {
        print(usage)
        return
      }
      throw HostError.invalid("unknown command \(area); see `paca bench help`")
    }

    guard let command = arguments.next() else {
      print(usage)
      return
    }

    if command == "help" || command == "--help" || command == "-h" {
      print(usage)
      return
    }

    if command == "machine" {
      let encoder = JSONEncoder()
      encoder.outputFormatting = [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]
      print(String(data: try encoder.encode(Machine.current()), encoding: .utf8) ?? "")
      return
    }

    if command == "version" {
      print("paca \(Machine.current().harnessRevision) (tart \(Tart.version()))")
      return
    }

    // Validates recorder/CSV plumbing without touching a VM. Used by CI and when
    // the harness itself changes.
    if command == "selftest" {
      let recorder = try Recorder(guestImage: "selftest")
      recorder.record(
        metric: "SELFTEST", driver: "none", workload: "synthetic",
        samples: (1...20).map { Double($0) / 10 }, unit: "s", note: "plumbing only")
      recorder.recordSingle(
        metric: "SELFTEST.single", driver: "none", value: 0.5, unit: "s")
      try recorder.flush()
      let csv = try String(
        contentsOf: recorder.directory.appendingPathComponent("results.csv"), encoding: .utf8)
      guard csv.contains("SELFTEST"), csv.contains("1.050") else {
        throw HostError.invalid("selftest: unexpected CSV:\n\(csv)")
      }
      try FileManager.default.removeItem(at: recorder.directory)
      print("selftest ok")
      return
    }

    switch command {
    case "e1", "e2", "e3", "e4", "e5", "all", "probe-a", "probe-b", "probe-cap":
      let base = try arguments.required("base")
      let options = try benchOptions(arguments, base: base)
      let recorder = try Recorder(
        runID: arguments.string("run-id"), guestImage: base)
      print("run \(recorder.runID) -> \(recorder.directory.path)")

      switch command {
      case "e1": try Bench.e1(recorder, options)
      case "e2": try Bench.e2(recorder, options)
      case "e3": try Bench.e3(recorder, options)
      case "e4": try Bench.e4(recorder, options)
      case "e5": try Bench.e5(recorder, options)
      case "probe-a": try Probes.stateRestore(recorder, options)
      case "probe-b": try Probes.headless(recorder, options)
      case "probe-cap": try Probes.macosCap(recorder, options)
      default:
        try Bench.e1(recorder, options)
        try Bench.e2(recorder, options)
        try Bench.e4(recorder, options)
        if options.fixture != nil { try Bench.e5(recorder, options) }
        if !options.densityLevels.isEmpty { try Bench.e3(recorder, options) }
      }

      try recorder.flush()
      print("\n" + recorder.table())
      print("wrote \(recorder.directory.path)")

    case "ssh-probe":
      let host = try arguments.required("host")
      let probe = RawVZ.sshProbe(host)
      print("authenticated=\(probe.authenticated) windowserver=\(probe.windowServerPID.map(String.init) ?? "none") "
        + "loginwindow=\(probe.loginwindowPID.map(String.init) ?? "none") guest=\(probe.guestVersion)")
      print(probe.raw)

    case "raw-headless":
      let vm = try arguments.required("vm")
      let seconds = arguments.double("seconds") ?? 180
      let graphics = arguments.flag("graphics")
      let recorder = try Recorder(
        runID: arguments.string("run-id"), guestImage: vm)
      let log = recorder.rawDirectory.appendingPathComponent(
        "raw-headless-\(graphics ? "graphics" : "nographics").log")
      let result = try await RawVZ.headlessBoot(
        vmDirectory: Tart.vmDirectory(vm), graphics: graphics, seconds: seconds, serialLog: log)
      recorder.recordSingle(
        metric: "PROBE_B.raw_boot", driver: "raw-vz",
        workload: result.variant, value: result.watchedSeconds, unit: "s",
        note: "state after watch: \(result.stateAfterWatch); disk \(result.diskBytesBefore) -> "
          + "\(result.diskBytesAfter) bytes; serial \(result.serialBytes) bytes")
      recorder.recordSingle(
        metric: "PROBE_B.raw_host_rss", driver: "raw-vz", workload: result.variant,
        value: result.hostRSSMiB, unit: "MiB",
        note: "probe process RSS only: VZ guest RAM is not attributed to the process, "
          + "so this is not E2")
      recorder.recordSingle(
        metric: "PROBE_B.raw_ssh", driver: "raw-vz", workload: result.variant,
        value: result.sshOpen ? 1 : 0, unit: "bool",
        note: "password login succeeded on \(result.guestIP ?? "unknown guest IP")")
      if let sshSeconds = result.sshSeconds {
        recorder.recordSingle(
          metric: "PROBE_B.raw_ssh_ready", driver: "raw-vz", workload: result.variant,
          value: sshSeconds, unit: "s",
          note: "from VZ start to a successful SSH login; guest \(result.guestVersion)")
      }
      recorder.recordSingle(
        metric: "PROBE_B.raw_windowserver", driver: "raw-vz", workload: result.variant,
        value: result.windowServerPID == nil ? 0 : 1, unit: "bool",
        note: "pgrep over SSH; pid=\(result.windowServerPID.map(String.init) ?? "none")")
      recorder.recordSingle(
        metric: "PROBE_B.raw_loginwindow", driver: "raw-vz", workload: result.variant,
        value: result.loginwindowPID == nil ? 0 : 1, unit: "bool",
        note: "pgrep over SSH; pid=\(result.loginwindowPID.map(String.init) ?? "none")")
      recorder.recordSingle(
        metric: "PROBE_B.raw_windowserver_log", driver: "raw-vz", workload: result.variant,
        value: Double(result.logWindowServerMentions), unit: "count",
        note: "WindowServer mentions in /var/log/system.log after a forced stop; "
          + "unified log not readable off-host")
      if !result.serialTail.isEmpty {
        recorder.note("raw-headless serial tail: \(result.serialTail.prefix(500))")
      }
      if !result.guestLogExcerpt.isEmpty {
        recorder.note("raw-headless guest log excerpt: \(result.guestLogExcerpt.prefix(500))")
      }
      try recorder.flush()
      print(recorder.table())

    case "raw-restore":
      let vm = try arguments.required("vm")
      let bootSeconds = arguments.double("boot-seconds") ?? 120
      let cycles = arguments.int("cycles") ?? 5
      let recorder = try Recorder(
        runID: arguments.string("run-id"), guestImage: vm)
      let stateURL = recorder.rawDirectory.appendingPathComponent("state.vzvmsave")
      let log = recorder.rawDirectory.appendingPathComponent("raw-restore-boot.log")
      let result = try await RawVZ.stateRestore(
        vmDirectory: Tart.vmDirectory(vm), bootSeconds: bootSeconds, cycles: cycles,
        serialLog: log, stateURL: stateURL)
      recorder.recordSingle(
        metric: "PROBE_A.raw_supported", driver: "raw-vz", workload: result.variant,
        value: result.saveRestoreSupported ? 1 : 0, unit: "bool",
        note: "configuration.validateSaveRestoreSupport()")
      if result.saveSeconds > 0 {
        recorder.recordSingle(
          metric: "PROBE_A.raw_save", driver: "raw-vz", workload: result.variant,
          value: result.saveSeconds, unit: "s")
        recorder.recordSingle(
          metric: "PROBE_A.raw_state_bytes", driver: "raw-vz", workload: result.variant,
          value: Double(result.snapshotBytes), unit: "B")
      }
      recorder.record(
        metric: "PROBE_A.raw_restore", driver: "raw-vz", workload: result.variant,
        samples: result.restoreSeconds, unit: "s",
        note: "restoreMachineStateFrom call only; guest readiness not observable until M1 agent")
      recorder.record(
        metric: "PROBE_A.raw_resume", driver: "raw-vz", workload: result.variant,
        samples: result.resumeSeconds, unit: "s",
        note: "VZ resume() call only")
      for failure in result.failures { recorder.note("raw restore \(failure)") }
      try recorder.flush()
      print(recorder.table())

    default:
      throw HostError.invalid("unknown bench command \(command); see `paca bench help`")
    }
  }

  static func benchOptions(_ arguments: Arguments, base: String) throws -> BenchOptions {
    let density = arguments.string("density").map { value in
      value.split(separator: ",").compactMap { Int($0.trimmingCharacters(in: .whitespaces)) }
    }
    return BenchOptions(
      base: base,
      samples: arguments.int("samples") ?? 20,
      warmup: arguments.int("warmup") ?? 1,
      guestMemoryMB: arguments.int("memory"),
      guestCPU: arguments.int("cpu"),
      densityLevels: density ?? [4],
      fixture: arguments.string("fixture").map { URL(fileURLWithPath: $0) }
    )
  }

  static let usage = """
    paca bench — M0 harness (see #1, #2)

    usage:
      paca bench machine
      paca bench e1|e2|e3|e4|e5|all --base <tart-vm>
          [--samples N] [--warmup N] [--memory MB] [--cpu N]
          [--density 4,8] [--fixture <git-repo>] [--run-id <id>]
      paca bench probe-a --base <tart-vm> [--samples N]   # state save/restore
      paca bench probe-b --base <tart-vm> [--samples N]   # headless (tart)
      paca bench probe-cap --base <tart-vm>                # concurrent-VM cap
      paca bench raw-headless --vm <tart-vm> [--seconds N] [--graphics]
      paca bench raw-restore --vm <tart-vm> [--boot-seconds N] [--cycles N]

    Results are written to bench/runs/<run-id>/ (results.csv, samples.csv,
    machine.json, run.json, README.md). Run from the repository root.

    `raw-*` commands use Virtualization.framework directly and need the binary
    to be signed with bench/paca.entitlements (see Scripts/build.sh).
    """
}

struct Arguments {
  private var values: [String]
  private var flags: Set<String> = []
  private var options: [String: String] = [:]

  init(_ values: [String]) {
    var remaining: [String] = []
    var index = 0
    while index < values.count {
      let value = values[index]
      if value.hasPrefix("--") {
        let body = value.dropFirst(2)
        if let equals = body.firstIndex(of: "=") {
          options[String(body[..<equals])] = String(body[body.index(after: equals)...])
        } else if index + 1 < values.count, !values[index + 1].hasPrefix("-") {
          options[String(body)] = values[index + 1]
          index += 1
        } else {
          flags.insert(String(body))
        }
      } else {
        remaining.append(value)
      }
      index += 1
    }
    self.values = remaining
  }

  mutating func next() -> String? {
    guard !values.isEmpty else { return nil }
    return values.removeFirst()
  }

  func string(_ key: String) -> String? { options[key] }
  func int(_ key: String) -> Int? { options[key].flatMap { Int($0) } }
  func double(_ key: String) -> Double? { options[key].flatMap(Double.init) }
  func flag(_ key: String) -> Bool { flags.contains(key) }

  func required(_ key: String) throws -> String {
    guard let value = options[key], !value.isEmpty else {
      throw HostError.invalid("missing --\(key)")
    }
    return value
  }
}
