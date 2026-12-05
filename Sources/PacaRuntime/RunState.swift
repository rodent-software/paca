import Foundation
import PacaOCI
import PacaSupport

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

  public static func list(home: URL = PacaHome.root) throws -> [(URL, RunState)] {
    let runs = home.appendingPathComponent("runs", isDirectory: true)
    let entries = (try? FileManager.default.contentsOfDirectory(
      at: runs, includingPropertiesForKeys: nil)) ?? []
    return entries.compactMap { entry in
      guard let state = try? load(from: entry) else { return nil }
      return (entry, state)
    }.sorted { $0.1.name < $1.1.name }
  }

  public static func find(name: String, home: URL = PacaHome.root) throws -> RunState {
    let directory = home.appendingPathComponent("runs", isDirectory: true)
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
