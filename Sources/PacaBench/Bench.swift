import Foundation
import PacaSupport

public struct BenchOptions {
  public var base: String
  public var samples: Int
  public var warmup: Int
  public var guestMemoryMB: Int?
  public var guestCPU: Int?
  public var densityLevels: [Int]
  public var fixture: URL?

  public init(
    base: String, samples: Int = 20, warmup: Int = 1, guestMemoryMB: Int? = nil,
    guestCPU: Int? = nil, densityLevels: [Int] = [4], fixture: URL? = nil
  ) {
    self.base = base
    self.samples = samples
    self.warmup = warmup
    self.guestMemoryMB = guestMemoryMB
    self.guestCPU = guestCPU
    self.densityLevels = densityLevels
    self.fixture = fixture
  }
}

public enum Bench {
  static let mebibyte = 1_048_576.0

  static func cloneName(_ prefix: String) -> String {
    "paca-\(prefix)-\(UUID().uuidString.prefix(8).lowercased())"
  }

  /// Boots a fresh clone of the base image and returns the clone name plus the
  /// timings of the phases that matter for E1.
  struct ColdBoot {
    var name: String
    var process: Process
    var cloneSeconds: Double
    var startSeconds: Double
    var readySeconds: Double
    var execSeconds: Double
    var totalSeconds: Double
  }

  static func coldBoot(
    _ recorder: Recorder, _ options: BenchOptions, prefix: String, configure: Bool = true,
    extraArguments: [String] = []
  ) throws -> ColdBoot {
    let name = cloneName(prefix)
    let log = recorder.rawDirectory.appendingPathComponent("\(name).log")

    let (_, cloneSeconds) = try Monotonic.measure {
      try Tart.clone(options.base, to: name)
    }
    if configure {
      try Tart.configure(name: name, memoryMB: options.guestMemoryMB, cpu: options.guestCPU)
    }

    let t0 = Monotonic.now()
    let process = try Tart.start(name: name, extraArguments: extraArguments, log: log)
    let startSeconds = Monotonic.now() - t0
    let readySeconds = try Tart.waitUntilReady(name: name, since: t0)

    captureGuestOS(recorder, name: name)

    var execs: [Double] = []
    for _ in 0..<3 {
      let (result, seconds) = try Monotonic.measure {
        try Tart.exec(name, ["/usr/bin/true"], timeout: 30)
      }
      guard result.succeeded else { throw HostError.commandFailed(result) }
      execs.append(seconds)
    }

    return ColdBoot(
      name: name,
      process: process,
      cloneSeconds: cloneSeconds,
      startSeconds: startSeconds,
      readySeconds: readySeconds,
      execSeconds: Summary(execs).p50,
      totalSeconds: cloneSeconds + readySeconds + Summary(execs).p50
    )
  }

  /// Records the guest's macOS version/build once per run.
  static func captureGuestOS(_ recorder: Recorder, name: String) {
    guard recorder.guestOS.isEmpty else { return }
    let guest = try? Tart.exec(
      name, ["/bin/sh", "-c", "sw_vers -productVersion; sw_vers -buildVersion"], timeout: 30)
    if let guest, guest.succeeded {
      recorder.guestOS = guest.stdout.split(separator: "\n").map(String.init)
        .joined(separator: " ")
    }
  }

  // MARK: - E1

  public static func e1(_ recorder: Recorder, _ options: BenchOptions) throws {
    var total: [Double] = []
    var boot: [Double] = []
    var clone: [Double] = []
    var exec: [Double] = []

    for index in 0..<(options.samples + options.warmup) {
      let warm = index < options.warmup
      let cold = try coldBoot(recorder, options, prefix: "e1")
      defer { Tart.destroy(cold.name, process: cold.process) }
      // The guest is ready; the measured unit is a command's exit.
      if warm { continue }
      total.append(cold.totalSeconds)
      boot.append(cold.readySeconds)
      clone.append(cold.cloneSeconds)
      exec.append(cold.execSeconds)
      print("E1 sample \(total.count): clone \(Format.number(cold.cloneSeconds))s "
        + "boot \(Format.number(cold.readySeconds))s "
        + "exec \(Format.number(cold.execSeconds))s")
    }

    recorder.record(
      metric: "E1.cold", driver: "tart", workload: "clone+run+/usr/bin/true",
      samples: total, unit: "s",
      note: "t_ready = clonefile clone + boot + guest agent + command exit; tart --no-graphics")
    recorder.record(
      metric: "E1.boot", driver: "tart", workload: "run+/usr/bin/true",
      samples: boot, unit: "s", note: "from tart run spawn to first successful exec")
    recorder.record(
      metric: "E1.clone", driver: "tart", workload: "clone", samples: clone, unit: "s")
    recorder.record(
      metric: "E1.exec", driver: "tart", workload: "/usr/bin/true", samples: exec, unit: "s",
      note: "warm guest agent exec, median of 3 per sample")
  }

  // MARK: - E2

  /// Host-wide memory state from `vm_stat`. VZ guest RAM does not appear in the
  /// tart process's RSS (it is not attributable to the process), so E2 has to be
  /// a host-wide delta around a boot.
  struct HostMemory {
    var availableMiB: Double  // free + speculative pages
    var wiredMiB: Double
    var compressedMiB: Double

    var description: String {
      "available=\(Format.number(availableMiB))MiB wired=\(Format.number(wiredMiB))MiB "
        + "compressed=\(Format.number(compressedMiB))MiB"
    }
  }

  static func hostMemory() throws -> HostMemory {
    let result = try Host.run(["/usr/bin/vm_stat"])
    guard result.succeeded else { throw HostError.commandFailed(result) }
    var pageSize = 16384.0
    var free = 0.0
    var speculative = 0.0
    var wired = 0.0
    var compressed = 0.0
    for line in result.stdout.split(separator: "\n") {
      if line.contains("page size of ") {
        let rest = line[line.range(of: "page size of ")!.upperBound...]
        pageSize = Double(rest.prefix { $0.isNumber }) ?? pageSize
      }
      func value() -> Double {
        let digits = line.drop { !$0.isNumber }.prefix { $0.isNumber }
        return Double(digits) ?? 0
      }
      if line.hasPrefix("Pages free:") { free = value() }
      if line.hasPrefix("Pages speculative:") { speculative = value() }
      if line.hasPrefix("Pages wired down:") { wired = value() }
      if line.hasPrefix("Pages occupied by compressor:") { compressed = value() }
    }
    let scale = pageSize / mebibyte
    return HostMemory(
      availableMiB: (free + speculative) * scale,
      wiredMiB: wired * scale,
      compressedMiB: compressed * scale)
  }

  /// Median of three samples taken a second apart, to damp unrelated host noise.
  static func hostMemorySettled() throws -> HostMemory {
    var samples: [HostMemory] = []
    for index in 0..<3 {
      if index > 0 { Thread.sleep(forTimeInterval: 1) }
      samples.append(try hostMemory())
    }
    return HostMemory(
      availableMiB: Summary(samples.map(\.availableMiB)).p50,
      wiredMiB: Summary(samples.map(\.wiredMiB)).p50,
      compressedMiB: Summary(samples.map(\.compressedMiB)).p50)
  }

  static func configuredMemoryMiB(_ base: String) -> Double? {
    let url = Tart.vmDirectory(base).appendingPathComponent("config.json")
    guard let data = try? Data(contentsOf: url),
          let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
          let bytes = object["memorySize"] as? NSNumber else { return nil }
    return bytes.doubleValue / mebibyte
  }

  public static func e2(_ recorder: Recorder, _ options: BenchOptions) throws {
    var hostDelta: [Double] = []
    var guestResident: [Double] = []
    var overhead: [Double] = []
    var overheadVsUsed: [Double] = []
    let configured = Double(options.guestMemoryMB ?? 0) > 0
      ? Double(options.guestMemoryMB!) : configuredMemoryMiB(options.base)

    for _ in 0..<options.samples {
      Thread.sleep(forTimeInterval: 5)
      _ = try? Host.run(["/bin/sync"])
      let before = try hostMemorySettled()

      let cold = try coldBoot(recorder, options, prefix: "e2")
      defer { Tart.destroy(cold.name, process: cold.process) }
      Thread.sleep(forTimeInterval: 10)
      let after = try hostMemorySettled()
      let guest = try guestResidentMiB(cold.name)
      let delta = before.availableMiB - after.availableMiB

      hostDelta.append(delta)
      guestResident.append(guest)
      if let configured {
        overhead.append(delta - configured)
        overheadVsUsed.append(delta - guest)
      }
      print("E2 sample: host delta \(Format.number(delta)) MiB "
        + "(configured \(configured.map(Format.number) ?? "?")) MiB, "
        + "guest resident \(Format.number(guest)) MiB")
      if delta < 0 {
        recorder.note("E2: host available memory rose during a boot; host was busy")
      }
      recorder.note(
        "E2 sample: before \(before.description); after \(after.description); "
          + "guest \(Format.number(guest)) MiB")
    }

    recorder.record(
      metric: "E2.host_delta", driver: "tart", workload: "idle",
      samples: hostDelta, unit: "MiB",
      note: "host vm_stat free+speculative drop across clone+boot+10s idle; VZ guest RAM "
        + "is not in the tart process RSS")
    recorder.record(
      metric: "E2.guest_resident", driver: "tart", workload: "idle",
      samples: guestResident, unit: "MiB",
      note: "guest vm_stat: active+inactive+speculative+wired+compressor")
    if !overhead.isEmpty {
      recorder.record(
        metric: "E2.overhead", driver: "tart", workload: "idle", samples: overhead, unit: "MiB",
        note: "host delta minus configured guest RAM (\(Format.number(configured ?? 0)) MiB); "
          + "the #1 target is <= 300 MiB")
      recorder.record(
        metric: "E2.overhead_vs_used", driver: "tart", workload: "idle",
        samples: overheadVsUsed, unit: "MiB",
        note: "host delta minus guest-reported resident pages")
    }
  }

  static func hostRSSMiB(pid: Int32) throws -> Double {
    let result = try Host.run(["/bin/ps", "-o", "rss=", "-p", String(pid)])
    guard result.succeeded, let kib = Double(result.stdout.trimmingCharacters(in: .whitespacesAndNewlines)) else {
      throw HostError.commandFailed(result)
    }
    return kib / 1024
  }

  static func guestResidentMiB(_ name: String) throws -> Double {
    let result = try Tart.exec(name, ["/usr/bin/vm_stat"], timeout: 30)
    guard result.succeeded else { throw HostError.commandFailed(result) }
    return try parseResidentMiB(result.stdout)
  }

  static func parseResidentMiB(_ vmStat: String) throws -> Double {
    var pageSize = 16384.0
    if let range = vmStat.range(of: "page size of ") {
      let rest = vmStat[range.upperBound...]
      if let end = rest.firstIndex(of: " ") {
        pageSize = Double(rest[..<end]) ?? pageSize
      }
    }
    let counted = [
      "Pages active", "Pages inactive", "Pages speculative", "Pages wired down",
      "Pages occupied by compressor",
    ]
    var pages = 0.0
    for line in vmStat.split(separator: "\n") {
      for key in counted where line.hasPrefix(key + ":") {
        let digits = line.drop { !$0.isNumber }.prefix { $0.isNumber || $0 == "." }
        pages += Double(digits) ?? 0
      }
    }
    guard pages > 0 else { throw HostError.invalid("could not parse vm_stat:\n\(vmStat)") }
    return pages * pageSize / mebibyte
  }

  // MARK: - E4

  public static func e4(_ recorder: Recorder, _ options: BenchOptions) throws {
    var cloneBytes: [Double] = []
    var warmBytes: [Double] = []
    var baseBytes: [Double] = []

    let volume = Tart.home.path
    baseBytes.append(try directoryBytes(Tart.vmDirectory(options.base)))

    for _ in 0..<options.samples {
      let freeBefore = try diskFreeBytes(volume)
      let cold = try coldBoot(recorder, options, prefix: "e4")
      defer { Tart.destroy(cold.name, process: cold.process) }
      let freeAfterClone = try diskFreeBytes(volume)

      // Exercise the guest so the clone is "warmed": caches for a couple of
      // system binaries, which is what a fresh boot does anyway.
      _ = try Tart.exec(
        cold.name, ["/bin/sh", "-c", "ls -la /System/Library/CoreServices >/dev/null && sync"],
        timeout: 60)
      Thread.sleep(forTimeInterval: 3)
      try Tart.stop(cold.name, process: cold.process)
      _ = try? Host.run(["/bin/sync"])
      let freeAfterWarm = try diskFreeBytes(volume)

      cloneBytes.append(Double(freeBefore - freeAfterClone))
      warmBytes.append(Double(freeAfterClone - freeAfterWarm))
      print("E4 sample: clone \(Format.bytes(Double(freeBefore - freeAfterClone))), "
        + "warm \(Format.bytes(Double(freeAfterClone - freeAfterWarm)))")
    }

    recorder.record(
      metric: "E4.clone_bytes", driver: "tart", workload: "clonefile",
      samples: cloneBytes, unit: "B",
      note: "volume free-space drop measured with df on the tart home volume")
    recorder.record(
      metric: "E4.warm_bytes", driver: "tart", workload: "clone+idle boot",
      samples: warmBytes, unit: "B", note: "free-space drop between clone and idle boot+stop")
    recorder.record(
      metric: "E4.base_bytes", driver: "tart", workload: options.base,
      samples: baseBytes, unit: "B", note: "du of the base VM directory, shared extents included")
    recorder.note(
      "E4 uses df free-space deltas, which are APFS-wide and noisy when other "
        + "processes write to the same volume; sample serially.")
  }

  static func diskFreeBytes(_ path: String) throws -> Int64 {
    let result = try Host.run(["/bin/df", "-k", path])
    guard result.succeeded else { throw HostError.commandFailed(result) }
    let lines = result.stdout.split(separator: "\n")
    guard lines.count >= 2 else { throw HostError.invalid("unexpected df output: \(result.stdout)") }
    let fields = lines[1].split(separator: " ", omittingEmptySubsequences: true)
    guard fields.count >= 4, let kib = Int64(fields[3]) else {
      throw HostError.invalid("unexpected df line: \(lines[1])")
    }
    return kib * 1024
  }

  static func directoryBytes(_ url: URL) throws -> Double {
    let result = try Host.run(["/usr/bin/du", "-sk", url.path])
    guard result.succeeded else { throw HostError.commandFailed(result) }
    guard let kib = Double(result.stdout.split(separator: "\t").first ?? "") else {
      throw HostError.invalid("unexpected du output: \(result.stdout)")
    }
    return kib * 1024
  }

  // MARK: - E3

  public static func e3(_ recorder: Recorder, _ options: BenchOptions) throws {
    for level in options.densityLevels {
      // macOS guests are capped by Apple's license (observed: 2 concurrent VMs
      // on this host, while Linux guests run 3+). A stray VM would silently
      // turn a density sample into a limit failure.
      let running = try Tart.list().filter { $0.Running }.map(\.Name)
      if !running.isEmpty {
        throw HostError.invalid(
          "E3 needs an otherwise idle host; VMs already running: \(running.joined(separator: ", "))")
      }
      var boots: [Double] = []
      var processes: [(String, Process, Double)] = []
      do {
        for _ in 0..<level {
          let name = cloneName("e3-\(level)")
          try Tart.clone(options.base, to: name)
          try Tart.configure(
            name: name, memoryMB: options.guestMemoryMB ?? 4096, cpu: options.guestCPU ?? 2)
          let log = recorder.rawDirectory.appendingPathComponent("\(name).log")
          let process = try Tart.start(name: name, log: log)
          processes.append((name, process, Monotonic.now()))
        }

        // Wait for every VM, recording the individual ready times. The check
        // is sequential but each failed check is short; p95 is what matters.
        var pending = processes
        while !pending.isEmpty {
          pending.removeAll { entry in
            let result = try? Tart.exec(entry.0, ["/usr/bin/true"], timeout: 10)
            guard let result, result.succeeded else { return false }
            boots.append(Monotonic.now() - entry.2)
            print("E3 level \(level): \(entry.0) ready in \(Format.number(boots.last!))s")
            return true
          }
          if pending.isEmpty { break }
          if let dead = pending.first(where: { !$0.1.isRunning }) {
            throw HostError.invalid("E3 level \(level): VM \(dead.0) exited before ready")
          }
          Thread.sleep(forTimeInterval: 0.2)
          if Monotonic.now() > processes.map(\.2).min()! + 1800 {
            throw HostError.invalid("E3 level \(level) did not become ready within 30 min")
          }
        }

        recorder.record(
          metric: "E3.ready", driver: "tart", workload: "level=\(level)",
          samples: boots, unit: "s",
          note: "\(level) idle VMs booted in parallel from one base; p95 across VMs")
      } catch {
        recorder.note("E3 level \(level) failed: \(error)")
      }
      for (name, process, _) in processes {
        Tart.destroy(name, process: process)
      }
    }
  }

  // MARK: - E5

  public static func e5(_ recorder: Recorder, _ options: BenchOptions) throws {
    guard let fixture = options.fixture else {
      throw HostError.invalid("E5 needs --fixture <repo>")
    }
    let repo = fixture.standardizedFileURL
    guard FileManager.default.fileExists(atPath: repo.appendingPathComponent(".git").path) else {
      throw HostError.invalid("\(repo.path) is not a git repository")
    }

    var hostStatus: [Double] = []
    for _ in 0..<options.samples {
      let (result, seconds) = try Monotonic.measure {
        try Host.run(["/usr/bin/git", "-C", repo.path, "status", "--porcelain"], timeout: 300)
      }
      guard result.succeeded else { throw HostError.commandFailed(result) }
      hostStatus.append(seconds)
    }

    let cold = try coldBoot(
      recorder, options, prefix: "e5", extraArguments: ["--dir", "repo:\(repo.path):ro"])
    defer { Tart.destroy(cold.name, process: cold.process) }
    let share = "/Volumes/My Shared Files/repo"

    var guestStatus: [Double] = []
    var guestLocal: [Double] = []
    var mountReady = true
    do {
      let deadline = Monotonic.now() + 120
      var mounted = false
      while Monotonic.now() < deadline {
        let check = try Tart.exec(cold.name, ["/bin/ls", share], timeout: 20)
        if check.succeeded { mounted = true; break }
        Thread.sleep(forTimeInterval: 0.5)
      }
      guard mounted else { throw HostError.invalid("virtiofs share \(share) did not mount") }

      let git = try Tart.exec(cold.name, ["/bin/sh", "-c", "command -v git"], timeout: 20)
      if !git.succeeded || git.stdout.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
        mountReady = false
        recorder.note("E5 guest git absent; skipping guest I/O rows (base image has no CLT)")
      } else {
        for _ in 0..<options.samples {
          let (result, seconds) = try Monotonic.measure {
            try Tart.exec(cold.name, ["/usr/bin/git", "-C", share, "status", "--porcelain"], timeout: 300)
          }
          guard result.succeeded else { throw HostError.commandFailed(result) }
          guestStatus.append(seconds)
        }

        // Copy-in comparison: same fixture on the guest's local disk.
        let tar = FileManager.default.temporaryDirectory.appendingPathComponent("paca-fixture.tar")
        defer { try? FileManager.default.removeItem(at: tar) }
        let pack = try Host.run(
          ["/usr/bin/tar", "-C", repo.path, "-cf", tar.path, "."], timeout: 600)
        guard pack.succeeded else { throw HostError.commandFailed(pack) }
        let unpack = try Tart.exec(
          cold.name,
          ["/bin/sh", "-c", "rm -rf /tmp/paca-fixture && mkdir -p /tmp/paca-fixture "
            + "&& /usr/bin/tar -xf - -C /tmp/paca-fixture"],
          timeout: 900, stdin: tar, interactive: true)
        guard unpack.succeeded else {
          recorder.note("E5 copy-in failed (tar -xf): \(unpack.combined)")
          throw HostError.commandFailed(unpack)
        }
        for _ in 0..<options.samples {
          let (result, seconds) = try Monotonic.measure {
            try Tart.exec(
              cold.name, ["/usr/bin/git", "-C", "/tmp/paca-fixture", "status", "--porcelain"],
              timeout: 300)
          }
          guard result.succeeded else { throw HostError.commandFailed(result) }
          guestLocal.append(seconds)
        }
      }
    } catch {
      recorder.note("E5 guest measurement failed: \(error)")
    }

    recorder.record(
      metric: "E5.git_status.host", driver: "bare-metal", workload: "git status --porcelain",
      samples: hostStatus, unit: "s", note: "fixture \(repo.lastPathComponent)")
    if !guestStatus.isEmpty {
      recorder.record(
        metric: "E5.git_status.guest_virtiofs", driver: "tart",
        workload: "git status --porcelain", samples: guestStatus, unit: "s",
        note: "ro virtiofs share at \(share)")
      recorder.record(
        metric: "E5.git_status.guest_local", driver: "tart",
        workload: "git status --porcelain", samples: guestLocal, unit: "s",
        note: "same fixture copied into the guest with tar")
      let host = Summary(hostStatus).p50
      if let shared = Summary(guestStatus).p50 as Double? {
        recorder.recordSingle(
          metric: "E5.ratio.virtiofs", driver: "tart", workload: "git status --porcelain",
          value: host / shared, unit: "ratio",
          note: "host p50 / guest-over-share p50; 1.0 is parity")
      }
      if let local = Summary(guestLocal).p50 as Double? {
        recorder.recordSingle(
          metric: "E5.ratio.local", driver: "tart", workload: "git status --porcelain",
          value: host / local, unit: "ratio",
          note: "host p50 / guest-local p50; 1.0 is parity")
      }
    }
    if !mountReady {
      recorder.note("E5 guest rows skipped: guest has no git")
    }
  }
}
