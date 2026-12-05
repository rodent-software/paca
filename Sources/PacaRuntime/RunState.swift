import Foundation
import PacaOCI
import PacaSupport

/// A live host directory exported to the guest over virtiofs.
public struct ShareSpec: Codable, Equatable {
  public var hostPath: String
  public var tag: String
  public var mountPoint: String
  public var readOnly: Bool

  public init(hostPath: String, tag: String, mountPoint: String, readOnly: Bool) {
    self.hostPath = hostPath
    self.tag = tag
    self.mountPoint = mountPoint
    self.readOnly = readOnly
  }

  /// `<host-dir>[:<tag>][:<guest-path>][:ro]`. Colons in host paths are not
  /// supported. The guest path must be an existing (or mountable) absolute path;
  /// prepared macOS images carry /workspace and /cache for Vole-style jobs.
  public static func parse(_ text: String, index: Int = 0) throws -> ShareSpec {
    var parts = text.split(separator: ":", omittingEmptySubsequences: false)
      .map(String.init)
    var readOnly = false
    if parts.last == "ro" {
      readOnly = true
      parts.removeLast()
    }
    guard let host = parts.first, host.hasPrefix("/") else {
      throw RuntimeError.config("share path must be absolute: \(text)")
    }
    var mountPoint: String?
    if let last = parts.last, parts.count >= 2, last.hasPrefix("/") {
      mountPoint = last
      parts.removeLast()
    }
    guard parts.count <= 2 else {
      throw RuntimeError.config(
        "share '\(text)' has too many colons (use <host-dir>[:<tag>][:<guest-path>][:ro])")
    }
    var isDirectory: ObjCBool = false
    guard FileManager.default.fileExists(atPath: host, isDirectory: &isDirectory),
          isDirectory.boolValue else {
      throw RuntimeError.config("share path is not a directory: \(host)")
    }
    var tag = parts.count == 2 ? parts[1] : ""
    if tag.isEmpty {
      tag = sanitizeTag(URL(fileURLWithPath: host).lastPathComponent)
    }
    if tag.isEmpty { tag = "share\(index)" }
    guard tag.count <= 32 else {
      throw RuntimeError.config("share tag '\(tag)' is longer than 32 characters")
    }
    let allowed = Set("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-")
    guard tag.allSatisfy({ allowed.contains($0) }) else {
      throw RuntimeError.config("invalid share tag '\(tag)'")
    }
    let target = mountPoint ?? "/Volumes/paca/\(tag)"
    guard target.hasPrefix("/"), target != "/" else {
      throw RuntimeError.config("share guest path must be an absolute path: \(target)")
    }
    guard !target.contains("\0"), !target.contains("\n") else {
      throw RuntimeError.config("share guest path has an invalid character")
    }
    guard !target.split(separator: "/").contains("..") else {
      throw RuntimeError.config("share guest path must not contain '..'")
    }
    return ShareSpec(
      hostPath: host, tag: tag, mountPoint: target, readOnly: readOnly)
  }

  static func sanitizeTag(_ text: String) -> String {
    let allowed = Set("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-")
    let mapped = String(text.map { allowed.contains($0) ? $0 : "-" })
    return String(mapped.prefix(32))
  }
}

/// On-disk state of a created (not ephemeral) run. Written by `paca create`,
/// read by `ps`/`exec`/`stop`/`rm`/`gc`, and updated by the VM host daemon.
public struct RunState: Codable, Equatable {
  public var name: String
  public var image: String
  public var imageDirectory: String
  public var runDirectory: String
  public var createdAt: String
  public var pid: Int32
  public var macAddress: String
  public var agentPort: UInt32
  /// Manual guest address assigned by the VM host after boot, if any.
  public var guestIP: String?
  /// `<host-port>:<guest-port>` mappings.
  public var publish: [String]?
  /// Opt-in live host directory shares, mounted by the guest at boot.
  public var shares: [ShareSpec]?
  /// OCI runtime-spec mapping: bundle path, process and rootfs details.
  public var bundle: String?
  public var processArgs: [String]?
  public var processEnv: [String]?
  public var processCwd: String?
  public var processTerminal: Bool?
  /// Guest user for the OCI main process (uid string or name).
  public var processUser: String?
  public var rootfsGuestPath: String?
  public var rootfsHostPath: String?
  public var annotations: [String: String]?
  /// Main process launched by `paca start`.
  public var mainStarted: Bool?
  public var mainPID: Int32?
  public var mainExit: Int32?

  public static let stateName = "run.json"
  public static let controlName = "control.sock"
  public static let readyName = "agent.ready"

  public var directoryURL: URL { URL(fileURLWithPath: runDirectory, isDirectory: true) }
  public var controlSocketPath: String {
    directoryURL.appendingPathComponent(Self.controlName).path
  }
  public var readyPath: String {
    directoryURL.appendingPathComponent(Self.readyName).path
  }
  public var isReady: Bool { FileManager.default.fileExists(atPath: readyPath) }

  /// A pid that exists and can be signalled (EPERM still means alive).
  public var isAlive: Bool {
    guard pid > 0 else { return false }
    if kill(pid, 0) == 0 { return true }
    return errno == EPERM
  }

  public static func load(from directory: URL) throws -> RunState {
    let url = directory.appendingPathComponent(stateName)
    guard let data = try? Data(contentsOf: url) else {
      throw RuntimeError.image("no \(stateName) in \(directory.path)")
    }
    do {
      return try JSONDecoder().decode(RunState.self, from: data)
    } catch {
      throw RuntimeError.image("could not decode \(url.path): \(error)")
    }
  }

  public func save() throws {
    let encoder = JSONEncoder()
    encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
    try encoder.encode(self).write(
      to: directoryURL.appendingPathComponent(Self.stateName))
  }

  private static let updateLock = NSLock()

  /// Read-modify-write under a process-wide lock. The daemon has several
  /// writers (network setup, main-process launch, exit reporting).
  public static func update(at directory: URL, _ body: (inout RunState) -> Void) throws {
    updateLock.lock()
    defer { updateLock.unlock() }
    var state = try load(from: directory)
    body(&state)
    try state.save()
  }

  public static func list(
    home: URL = PacaHome.root, root: URL? = nil
  ) throws -> [(URL, RunState)] {
    let runs = (root ?? home).appendingPathComponent("runs", isDirectory: true)
    let entries = (try? FileManager.default.contentsOfDirectory(
      at: runs, includingPropertiesForKeys: nil)) ?? []
    return entries.compactMap { entry in
      guard let state = try? load(from: entry) else { return nil }
      return (entry, state)
    }.sorted { $0.1.name < $1.1.name }
  }

  public static func find(
    name: String, home: URL = PacaHome.root, root: URL? = nil
  ) throws -> RunState {
    let directory = (root ?? home).appendingPathComponent("runs", isDirectory: true)
      .appendingPathComponent(name, isDirectory: true)
    let state = try load(from: directory)
    guard state.name == name else {
      throw RuntimeError.image("run \(name) has mismatched state")
    }
    return state
  }

  public static func isValidName(_ name: String) -> Bool {
    guard !name.isEmpty, name.count <= 64 else { return false }
    let allowed = Set("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-")
    return name.allSatisfy { allowed.contains($0) }
  }
}
