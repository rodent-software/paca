import Foundation
import PacaSupport

/// Thin, explicit wrapper over the baseline `tart` CLI. Nothing here is product
/// code: the M0 harness measures tart, it does not reimplement it.
public enum Tart {
  public static var home: URL {
    if let custom = ProcessInfo.processInfo.environment["TART_HOME"] {
      return URL(fileURLWithPath: custom, isDirectory: true)
    }
    return FileManager.default.homeDirectoryForCurrentUser
      .appendingPathComponent(".tart", isDirectory: true)
  }

  public static func vmDirectory(_ name: String) -> URL {
    home.appendingPathComponent("vms", isDirectory: true)
      .appendingPathComponent(name, isDirectory: true)
  }

  public static func stateFile(_ name: String) -> URL {
    vmDirectory(name).appendingPathComponent("state.vzvmsave")
  }

  public static func version() -> String {
    Host.line("/usr/bin/env", "tart", "--version") ?? "absent"
  }

  public struct ListEntry: Decodable {
    let Name: String
    let Running: Bool
    let State: String
  }

  public static func list() throws -> [ListEntry] {
    let result = try Host.run(["/usr/bin/env", "tart", "list", "--format", "json"])
    guard result.succeeded else { throw HostError.commandFailed(result) }
    return try JSONDecoder().decode([ListEntry].self, from: Data(result.stdout.utf8))
  }

  public static func exists(_ name: String) throws -> Bool {
    try list().contains { $0.Name == name }
  }

  public static func isRunning(_ name: String) throws -> Bool {
    try list().first { $0.Name == name }?.Running ?? false
  }

  public static func clone(_ base: String, to name: String) throws {
    if try exists(name) { try delete(name) }
    let result = try Host.run(["/usr/bin/env", "tart", "clone", base, name], timeout: 600)
    guard result.succeeded else { throw HostError.commandFailed(result) }
  }

  public static func delete(_ name: String) throws {
    if try isRunning(name) {
      try stop(name)
    }
    for attempt in 0..<5 {
      let result = try Host.run(["/usr/bin/env", "tart", "delete", name], timeout: 120)
      if result.succeeded { return }
      if attempt == 4 { throw HostError.commandFailed(result) }
      Thread.sleep(forTimeInterval: 0.5)
    }
  }

  public static func configure(name: String, memoryMB: Int? = nil, cpu: Int? = nil) throws {
    var argv = ["/usr/bin/env", "tart", "set", name]
    if let cpu { argv += ["--cpu", String(cpu)] }
    if let memoryMB { argv += ["--memory", String(memoryMB)] }
    guard argv.count > 4 else { return }
    let result = try Host.run(argv, timeout: 60)
    guard result.succeeded else { throw HostError.commandFailed(result) }
  }

  /// Starts `tart run` in the background. The returned process is the
  /// long-lived VM owner; stdout/stderr go to `log`.
  @discardableResult
  public static func start(
    name: String, extraArguments: [String] = [], log: URL
  ) throws -> Process {
    FileManager.default.createFile(atPath: log.path, contents: nil)
    let handle = try FileHandle(forWritingTo: log)
    let process = Process()
    process.executableURL = URL(fileURLWithPath: "/usr/bin/env")
    process.arguments = ["tart", "run", "--no-graphics"] + extraArguments + [name]
    process.standardOutput = handle
    process.standardError = handle
    process.standardInput = FileHandle.nullDevice
    try process.run()
    return process
  }

  public static func exec(
    _ name: String, _ command: [String], timeout: Double? = 60, stdin: URL? = nil,
    interactive: Bool = false
  ) throws -> CommandResult {
    var argv = ["/usr/bin/env", "tart", "exec"]
    if interactive { argv.append("-i") }
    argv.append(name)
    argv += command
    return try Host.run(argv, stdin: stdin, timeout: timeout)
  }

  /// Polls the guest agent until a trivial command succeeds.
  @discardableResult
  public static func waitUntilReady(
    name: String, since start: Double, timeout: Double = 900, poll: Double = 0.1
  ) throws -> Double {
    let deadline = start + timeout
    var lastError = ""
    while Monotonic.now() < deadline {
      let result = try? exec(name, ["/usr/bin/true"], timeout: 10)
      if let result, result.succeeded {
        return Monotonic.now() - start
      }
      if let result, !result.timedOut {
        lastError = result.combined.trimmingCharacters(in: .whitespacesAndNewlines)
      }
      Thread.sleep(forTimeInterval: poll)
    }
    throw HostError.invalid(
      "VM \(name) did not become ready within \(Int(timeout))s (last: \(lastError))")
  }

  public static func stop(_ name: String, process: Process? = nil, timeout: Double = 120) throws {
    if try !isRunning(name) {
      if let process, process.isRunning { process.terminate() }
      return
    }
    _ = try? Host.run(["/usr/bin/env", "tart", "stop", name], timeout: 30)
    let deadline = Monotonic.now() + timeout
    while Monotonic.now() < deadline {
      if try !isRunning(name) {
        if let process, process.isRunning {
          let killDeadline = Monotonic.now() + 5
          while process.isRunning && Monotonic.now() < killDeadline {
            Thread.sleep(forTimeInterval: 0.05)
          }
          if process.isRunning { kill(process.processIdentifier, SIGKILL) }
        }
        return
      }
      Thread.sleep(forTimeInterval: 0.1)
    }
    if let process, process.isRunning { kill(process.processIdentifier, SIGKILL) }
    throw HostError.invalid("VM \(name) did not stop within \(Int(timeout))s")
  }

  /// Suspends a running, suspendable VM and waits for the state file.
  public static func suspend(_ name: String, timeout: Double = 300) throws -> Double {
    let state = stateFile(name)
    let started = Monotonic.now()
    try? FileManager.default.removeItem(at: state)
    let result = try Host.run(["/usr/bin/env", "tart", "suspend", name], timeout: 30)
    guard result.succeeded else { throw HostError.commandFailed(result) }
    let deadline = started + timeout
    while Monotonic.now() < deadline {
      if FileManager.default.fileExists(atPath: state.path), try !isRunning(name) {
        return Monotonic.now() - started
      }
      Thread.sleep(forTimeInterval: 0.05)
    }
    throw HostError.invalid("VM \(name) did not write a suspend state within \(Int(timeout))s")
  }

  @discardableResult
  public static func destroy(_ name: String, process: Process? = nil) -> Bool {
    do {
      try stop(name, process: process)
      try delete(name)
      return true
    } catch {
      FileHandle.standardError.write(Data("warning: could not remove \(name): \(error)\n".utf8))
      return false
    }
  }
}
