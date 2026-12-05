import CryptoKit
import Foundation

/// The VM configuration stored in an assembled image's `config.json`. This is
/// tart's config schema; Paca consumes it so existing tart images work.
public struct GuestConfig: Codable {
  public struct Display: Codable {
    public var width: Int
    public var height: Int
  }

  public var version: Int?
  public var os: String
  public var arch: String?
  public var cpuCount: Int
  public var cpuCountMin: Int?
  public var memorySize: UInt64
  public var memorySizeMin: UInt64?
  public var macAddress: String
  public var display: Display?
  public var diskFormat: String?
  public var ecid: String?
  public var hardwareModel: String?
  public var machineIdentifier: String?

  public var isMacOS: Bool { os == "darwin" }

  public static func load(from directory: URL) throws -> GuestConfig {
    let url = directory.appendingPathComponent("config.json")
    guard let data = try? Data(contentsOf: url) else {
      throw RuntimeError.config("missing \(url.path)")
    }
    do {
      return try JSONDecoder().decode(GuestConfig.self, from: data)
    } catch {
      throw RuntimeError.config("could not decode \(url.path): \(error)")
    }
  }

  public func save(to directory: URL) throws {
    let encoder = JSONEncoder()
    encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
    try encoder.encode(self).write(to: directory.appendingPathComponent("config.json"))
  }
}

public enum RuntimeError: Error, CustomStringConvertible {
  case config(String)
  case vm(String)
  case network(String)
  case ssh(String)
  case image(String)

  public var description: String {
    switch self {
    case .config(let message): return "configuration: \(message)"
    case .vm(let message): return "virtual machine: \(message)"
    case .network(let message): return "guest network: \(message)"
    case .ssh(let message): return "guest exec: \(message)"
    case .image(let message): return "image: \(message)"
    }
  }
}

public enum MACAddress {
  /// A random, unicast, locally administered address, so every run gets its own
  /// DHCP lease and cannot collide with another VM or a previous run.
  public static func randomLocallyAdministered() -> String {
    var bytes = (0..<6).map { _ in UInt8.random(in: 0...255) }
    bytes[0] = (bytes[0] | 0x02) & 0xFE
    return bytes.map { String(format: "%02x", $0) }.joined(separator: ":")
  }

  /// A stable address derived from a seed. Reusing addresses keeps the host's
  /// DHCP lease table from growing by one entry per boot, which is what random
  /// MACs did (and vmnet started handing out no leases).
  public static func stable(seed: String) -> String {
    var hasher = SHA256()
    hasher.update(data: Data(seed.utf8))
    let digest = Array(hasher.finalize())
    var bytes: [UInt8] = [0x02]
    bytes.append(contentsOf: digest.prefix(5))
    return bytes.map { String(format: "%02x", $0) }.joined(separator: ":")
  }

  public static func isValidLocallyAdministered(_ address: String) -> Bool {
    let parts = address.split(separator: ":")
    guard parts.count == 6 else { return false }
    let bytes = parts.compactMap { UInt8($0, radix: 16) }
    guard bytes.count == 6 else { return false }
    return (bytes[0] & 0x01) == 0 && (bytes[0] & 0x02) != 0
  }
}
