import Foundation

/// Result of a host command.
public struct CommandResult {
  public let argv: [String]
  public let status: Int32
  public let stdout: String
  public let stderr: String
  public let seconds: Double
  public let timedOut: Bool

  public var succeeded: Bool { status == 0 && !timedOut }

  public var combined: String {
    stdout.isEmpty ? stderr : (stderr.isEmpty ? stdout : stdout + stderr)
  }
}

public enum HostError: Error, CustomStringConvertible {
  case commandFailed(CommandResult)
  case missingTool(String)
  case invalid(String)

  public var description: String {
    switch self {
    case .commandFailed(let r):
      return "command failed (\(r.status)): \(r.argv.joined(separator: " "))\n\(r.combined)"
    case .missingTool(let tool):
      return "required tool not found: \(tool)"
    case .invalid(let message):
      return message
    }
  }
}

/// Runs host commands with output redirected to temporary files so that a
/// chatty child process can never deadlock on a full pipe.
public enum Host {
  public static func which(_ tool: String) -> String? {
    let result = try? run(["/usr/bin/which", tool])
    guard let result, result.succeeded else { return nil }
    let path = result.stdout.trimmingCharacters(in: .whitespacesAndNewlines)
    return path.isEmpty ? nil : path
  }

  public static func require(_ tool: String) throws {
    guard which(tool) != nil else { throw HostError.missingTool(tool) }
  }

  @discardableResult
  public static func run(
    _ argv: [String],
    cwd: URL? = nil,
    env: [String: String]? = nil,
    stdin: URL? = nil,
    timeout: Double? = nil
  ) throws -> CommandResult {
    precondition(!argv.isEmpty, "empty command")
    let started = Monotonic.now()

    let tmp = FileManager.default.temporaryDirectory
      .appendingPathComponent("paca-host-\(UUID().uuidString)", isDirectory: true)
    try FileManager.default.createDirectory(at: tmp, withIntermediateDirectories: true)
    defer { try? FileManager.default.removeItem(at: tmp) }

    let outURL = tmp.appendingPathComponent("stdout")
    let errURL = tmp.appendingPathComponent("stderr")
    FileManager.default.createFile(atPath: outURL.path, contents: nil)
    FileManager.default.createFile(atPath: errURL.path, contents: nil)

    let out = try FileHandle(forWritingTo: outURL)
    let err = try FileHandle(forWritingTo: errURL)
    defer {
      try? out.close()
      try? err.close()
    }

    let process = Process()
    process.executableURL = URL(fileURLWithPath: argv[0])
    process.arguments = Array(argv.dropFirst())
    if let cwd { process.currentDirectoryURL = cwd }
    if let env {
      process.environment = ProcessInfo.processInfo.environment.merging(env) { _, new in new }
    }
    process.standardOutput = out
    process.standardError = err
    var stdinHandle: FileHandle?
    if let stdin {
      let handle = try FileHandle(forReadingFrom: stdin)
      stdinHandle = handle
      process.standardInput = handle
    } else {
      process.standardInput = FileHandle.nullDevice
    }

    try process.run()

    var timedOut = false
    if let timeout {
      let deadline = Date().addingTimeInterval(timeout)
      while process.isRunning && Date() < deadline {
        Thread.sleep(forTimeInterval: 0.02)
      }
      if process.isRunning {
        timedOut = true
        process.terminate()
        let killDeadline = Date().addingTimeInterval(5)
        while process.isRunning && Date() < killDeadline {
          Thread.sleep(forTimeInterval: 0.02)
        }
        if process.isRunning {
          kill(process.processIdentifier, SIGKILL)
        }
      }
    }
    process.waitUntilExit()
    try? stdinHandle?.close()

    func read(_ url: URL) -> String {
      (try? String(contentsOf: url, encoding: .utf8)) ?? ""
    }

    return CommandResult(
      argv: argv,
      status: process.terminationStatus,
      stdout: read(outURL),
      stderr: read(errURL),
      seconds: Monotonic.now() - started,
      timedOut: timedOut
    )
  }

  /// Returns the first line of a command's stdout, trimmed.
  public static func line(_ argv: String...) -> String? {
    guard let result = try? run(argv), result.succeeded else { return nil }
    return result.stdout.split(separator: "\n").first.map(String.init)?
      .trimmingCharacters(in: .whitespaces)
  }
}

/// Monotonic clock in seconds.
public enum Monotonic {
  public static func now() -> Double {
    Double(DispatchTime.now().uptimeNanoseconds) / 1_000_000_000
  }

  public static func measure<T>(_ body: () throws -> T) rethrows -> (T, Double) {
    let start = now()
    let value = try body()
    return (value, now() - start)
  }
}

/// Facts about the machine every benchmark row is pinned to.
public struct Machine: Codable {
  public var model: String
  public var chip: String
  public var cores: Int
  public var memoryBytes: UInt64
  public var macOSVersion: String
  public var macOSBuild: String
  public var hostname: String
  public var tartVersion: String
  public var swiftVersion: String
  public var harnessRevision: String
  public var harnessDirty: Bool

  public var memoryGiB: Int { Int(memoryBytes / 1_073_741_824) }

  public static func current() -> Machine {
    func sysctl(_ name: String) -> String {
      Host.line("/usr/sbin/sysctl", "-n", name) ?? "unknown"
    }
    let revision = Host.line("/usr/bin/git", "rev-parse", "--short", "HEAD") ?? "unknown"
    let dirty = (try? Host.run(["/usr/bin/git", "status", "--porcelain"]))
      .map { !$0.stdout.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty } ?? false

    return Machine(
      model: sysctl("hw.model"),
      chip: sysctl("machdep.cpu.brand_string"),
      cores: Int(sysctl("hw.ncpu")) ?? 0,
      memoryBytes: UInt64(sysctl("hw.memsize")) ?? 0,
      macOSVersion: Host.line("/usr/bin/sw_vers", "-productVersion") ?? "unknown",
      macOSBuild: Host.line("/usr/bin/sw_vers", "-buildVersion") ?? "unknown",
      hostname: Host.line("/bin/hostname") ?? "unknown",
      tartVersion: Host.line("/usr/bin/env", "tart", "--version") ?? "absent",
      swiftVersion: (Host.line("/usr/bin/env", "swift", "--version") ?? "unknown"),
      harnessRevision: revision + (dirty ? "-dirty" : ""),
      harnessDirty: dirty
    )
  }
}

public enum JSONWriter {
  public static func write<T: Encodable>(_ value: T, to url: URL) throws {
    let encoder = JSONEncoder()
    encoder.outputFormatting = [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]
    try encoder.encode(value).write(to: url)
  }
}
