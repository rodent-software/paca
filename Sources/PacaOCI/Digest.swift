import CryptoKit
import Foundation

/// A content digest, currently `sha256:<64 hex>`.
public struct Digest: Equatable, Hashable, CustomStringConvertible, Sendable {
  public let algorithm: String
  public let hex: String

  public init?(string: String) {
    let parts = string.split(separator: ":", maxSplits: 1)
    guard parts.count == 2 else { return nil }
    let algorithm = String(parts[0]).lowercased()
    let hex = String(parts[1]).lowercased()
    guard algorithm == "sha256" else { return nil }
    let allowed = CharacterSet(charactersIn: "0123456789abcdef")
    guard hex.count == 64, hex.unicodeScalars.allSatisfy({ allowed.contains($0) }) else {
      return nil
    }
    self.algorithm = algorithm
    self.hex = hex
  }

  public static func sha256(_ data: Data) -> Digest {
    let hash = SHA256.hash(data: data)
    return Digest(
      algorithm: "sha256", hex: hash.map { String(format: "%02x", $0) }.joined())
  }

  init(algorithm: String, hex: String) {
    self.algorithm = algorithm
    self.hex = hex
  }

  public var string: String { "\(algorithm):\(hex)" }
  public var description: String { string }

  /// Hashes a file without loading it into memory.
  public static func hashFile(_ url: URL, chunkSize: Int = 4 * 1024 * 1024) throws -> Digest {
    let handle = try FileHandle(forReadingFrom: url)
    defer { try? handle.close() }
    var hasher = SHA256()
    while true {
      let data = try handle.read(upToCount: chunkSize) ?? Data()
      if data.isEmpty { break }
      hasher.update(data: data)
    }
    let hex = hasher.finalize().map { String(format: "%02x", $0) }.joined()
    return Digest(algorithm: "sha256", hex: hex)
  }

  public func matches(_ data: Data) -> Bool {
    switch algorithm {
    case "sha256": return Digest.sha256(data) == self
    default: return false
    }
  }
}

public enum DigestError: Error, CustomStringConvertible {
  case mismatch(expected: Digest, actual: Digest)

  public var description: String {
    switch self {
    case .mismatch(let expected, let actual):
      return "digest mismatch: expected \(expected), got \(actual)"
    }
  }
}
