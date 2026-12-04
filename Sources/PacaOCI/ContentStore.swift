import Foundation

/// A local content-addressed blob store with an OCI image layout marker:
///
///     <root>/oci-layout
///     <root>/blobs/sha256/<hex>
///
/// Blobs are immutable; writing the same bytes twice is a no-op. Writes are
/// atomic (temporary file in the same directory, then rename).
/// Where Paca keeps its state: `$PACA_HOME` or `~/.paca`.
public enum PacaHome {
  public static var root: URL {
    if let home = ProcessInfo.processInfo.environment["PACA_HOME"] {
      return URL(fileURLWithPath: home, isDirectory: true)
    }
    return FileManager.default.homeDirectoryForCurrentUser
      .appendingPathComponent(".paca", isDirectory: true)
  }

  public static var store: URL { root.appendingPathComponent("store", isDirectory: true) }
  public static var vms: URL { root.appendingPathComponent("vms", isDirectory: true) }
}

public final class ContentStore {
  public let root: URL

  public static var defaultRoot: URL { PacaHome.store }

  public init(root: URL? = nil) throws {
    self.root = (root ?? Self.defaultRoot).standardizedFileURL
    try FileManager.default.createDirectory(
      at: self.root.appendingPathComponent("blobs/sha256", isDirectory: true),
      withIntermediateDirectories: true)
    let layout = self.root.appendingPathComponent("oci-layout")
    if !FileManager.default.fileExists(atPath: layout.path) {
      try Data(#"{"imageLayoutVersion":"1.0.0"}"#.utf8).write(to: layout, options: .atomic)
    }
  }

  public func path(for digest: Digest) -> URL {
    root.appendingPathComponent("blobs")
      .appendingPathComponent(digest.algorithm)
      .appendingPathComponent(digest.hex)
  }

  public func contains(_ digest: Digest) -> Bool {
    FileManager.default.fileExists(atPath: path(for: digest).path)
  }

  public func data(_ digest: Digest, verify: Bool = true) throws -> Data? {
    let url = path(for: digest)
    guard FileManager.default.fileExists(atPath: url.path) else { return nil }
    let data = try Data(contentsOf: url)
    if verify && !digest.matches(data) {
      throw DigestError.mismatch(expected: digest, actual: Digest.sha256(data))
    }
    return data
  }

  @discardableResult
  public func put(_ data: Data) throws -> Digest {
    let digest = Digest.sha256(data)
    let url = path(for: digest)
    if FileManager.default.fileExists(atPath: url.path) { return digest }
    try FileManager.default.createDirectory(
      at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
    let temporary = url.deletingLastPathComponent()
      .appendingPathComponent(".\(digest.hex).\(UUID().uuidString)")
    try data.write(to: temporary, options: .atomic)
    // rename(2) is atomic; FileManager.replaceItem is heavier than needed here.
    if rename(temporary.path, url.path) != 0 {
      try? FileManager.default.removeItem(at: temporary)
      throw ContentStoreError.writeFailed(url.path, errno)
    }
    return digest
  }

  /// Writes a blob only if its bytes hash to `expected`, otherwise throws.
  @discardableResult
  public func put(_ data: Data, expecting expected: Digest) throws -> Digest {
    guard expected.matches(data) else {
      throw DigestError.mismatch(expected: expected, actual: Digest.sha256(data))
    }
    return try put(data)
  }

  public func allDigests() throws -> [Digest] {
    let directory = root.appendingPathComponent("blobs/sha256", isDirectory: true)
    let names = try FileManager.default.contentsOfDirectory(atPath: directory.path)
    return names.compactMap { Digest(string: "sha256:\($0)") }.sorted { $0.hex < $1.hex }
  }

  public func totalBytes() throws -> UInt64 {
    var total: UInt64 = 0
    for digest in try allDigests() {
      let values = try path(for: digest).resourceValues(forKeys: [.fileSizeKey])
      total += UInt64(values.fileSize ?? 0)
    }
    return total
  }
}

public enum ContentStoreError: Error, CustomStringConvertible {
  case writeFailed(String, Int32)

  public var description: String {
    switch self {
    case .writeFailed(let path, let code):
      return "could not write \(path): \(String(cString: strerror(code)))"
    }
  }
}
