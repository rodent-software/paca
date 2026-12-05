import Foundation

/// The subset of the OCI runtime-spec bundle Paca understands. Paca is not a
/// namespace/cgroup runtime: this is a documented mapping onto a macOS guest,
/// not a port of runc.
public struct BundleConfig: Codable {
  public struct Process: Codable {
    public struct User: Codable {
      public var uid: UInt32?
      public var gid: UInt32?
    }
    public var args: [String]?
    public var env: [String]?
    public var cwd: String?
    public var terminal: Bool?
    public var user: User?
  }

  public struct Root: Codable {
    public var path: String
    public var readonly: Bool?
  }

  public var ociVersion: String?
  public var process: Process?
  public var root: Root?
  public var hostname: String?
  public var annotations: [String: String]?
}

public enum OCIContract {
  public static let rootfsTag = "paca-rootfs"
  public static let rootfsMountPoint = "/Volumes/paca/rootfs"
  public static let imageAnnotation = "org.paca.image"

  public struct Bundle {
    public var directory: URL
    public var config: BundleConfig
    public var rootfs: URL
  }

  public static func loadBundle(_ path: String) throws -> Bundle {
    let directory = URL(fileURLWithPath: path, isDirectory: true).standardizedFileURL
    let configURL = directory.appendingPathComponent("config.json")
    guard let data = try? Data(contentsOf: configURL) else {
      throw RuntimeError.config("no config.json in bundle \(directory.path)")
    }
    let config: BundleConfig
    do {
      config = try JSONDecoder().decode(BundleConfig.self, from: data)
    } catch {
      throw RuntimeError.config("could not decode \(configURL.path): \(error)")
    }
    guard let root = config.root, !root.path.isEmpty else {
      throw RuntimeError.config("bundle config has no root.path")
    }
    let rootfs = root.path.hasPrefix("/")
      ? URL(fileURLWithPath: root.path, isDirectory: true)
      : directory.appendingPathComponent(root.path, isDirectory: true)
    var isDirectory: ObjCBool = false
    guard FileManager.default.fileExists(atPath: rootfs.path, isDirectory: &isDirectory),
          isDirectory.boolValue else {
      throw RuntimeError.config("bundle rootfs is not a directory: \(rootfs.path)")
    }
    return Bundle(directory: directory, config: config, rootfs: rootfs)
  }

  /// Maps an absolute process path into the shared rootfs only when that path
  /// actually exists there; otherwise it is assumed to be a guest path (for
  /// example /bin/sh, which the macOS image provides).
  public static func mapPath(_ path: String, rootfsHost: String?, mountPoint: String?) -> String {
    guard let rootfsHost, let mountPoint, !rootfsHost.isEmpty else { return path }
    // Relative argv[0] is a PATH lookup in the guest; only absolute paths can
    // be mapped into the shared rootfs.
    guard path.hasPrefix("/") else { return path }
    let inRootfs = rootfsHost + path
    if FileManager.default.fileExists(atPath: inRootfs) {
      return mountPoint + path
    }
    return path
  }

  public static func mapCommand(
    _ command: [String], rootfsHost: String?, mountPoint: String?
  ) -> [String] {
    guard let first = command.first else { return command }
    return [mapPath(first, rootfsHost: rootfsHost, mountPoint: mountPoint)]
      + command.dropFirst()
  }

  public static func mapCwd(
    _ cwd: String?, rootfsHost: String?, mountPoint: String?
  ) -> String? {
    guard let mountPoint, let rootfsHost, !rootfsHost.isEmpty else { return cwd }
    let value = cwd ?? "/"
    if value == "/" { return mountPoint }
    if value.hasPrefix("/") { return mountPoint + value }
    return mountPoint + "/" + value
  }

  public static func environment(_ entries: [String]?) -> [String: String] {
    var result: [String: String] = [:]
    for entry in entries ?? [] {
      guard let equals = entry.firstIndex(of: "=") else { continue }
      result[String(entry[..<equals])] = String(entry[entry.index(after: equals)...])
    }
    return result
  }

  public static func status(_ state: RunState) -> String {
    if !state.isAlive { return "stopped" }
    if state.mainExit != nil || !state.isAlive { return "stopped" }
    if state.mainStarted == true { return "running" }
    return "created"
  }

  public static func stateJSON(_ state: RunState) throws -> Data {
    var object: [String: Any] = [
      "ociVersion": "1.0.2",
      "id": state.name,
      "status": status(state),
      "pid": status(state) == "stopped" ? 0 : state.pid,
    ]
    if let bundle = state.bundle { object["bundle"] = bundle }
    if let annotations = state.annotations, !annotations.isEmpty {
      object["annotations"] = annotations
    }
    return try JSONSerialization.data(withJSONObject: object, options: [.sortedKeys])
  }

  /// Accepts "TERM", "SIGTERM", "9" and friends.
  public static func signal(_ text: String) -> Int32? {
    let upper = text.uppercased()
    let name = upper.hasPrefix("SIG") ? String(upper.dropFirst(3)) : upper
    switch name {
    case "HUP": return SIGHUP
    case "INT": return SIGINT
    case "QUIT": return SIGQUIT
    case "KILL": return SIGKILL
    case "TERM": return SIGTERM
    case "USR1": return SIGUSR1
    case "USR2": return SIGUSR2
    case "STOP": return SIGSTOP
    case "CONT": return SIGCONT
    default: return Int32(name)
    }
  }

  /// Path to the share entry describing a bundle rootfs.
  public static func rootfsShare(_ bundle: Bundle) -> ShareSpec {
    ShareSpec(
      hostPath: bundle.rootfs.path,
      tag: rootfsTag,
      mountPoint: rootfsMountPoint,
      readOnly: bundle.config.root?.readonly ?? false)
  }
}
