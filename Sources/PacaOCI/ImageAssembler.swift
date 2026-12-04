import Darwin
import Foundation

/// Where image blobs come from. The assembler is deliberately independent of
/// the network so the format handling can be tested with in-memory blobs.
public protocol BlobSource {
  func blob(digest: Digest, size: Int) async throws -> Data
}

/// Serves blobs from the local content store, falling back to the registry and
/// caching what it downloads. Every path verifies the digest.
public final class CachingBlobSource: BlobSource {
  public let store: ContentStore
  public let remote: RegistryClient

  public init(store: ContentStore, remote: RegistryClient) {
    self.store = store
    self.remote = remote
  }

  public func blob(digest: Digest, size: Int) async throws -> Data {
    if let data = try store.data(digest) { return data }
    let data = try await remote.fetchBlob(digest, expectedSize: size > 0 ? size : nil)
    try store.put(data, expecting: digest)
    return data
  }
}

public enum TartMediaType {
  public static let config = "application/vnd.cirruslabs.tart.config.v1"
  public static let diskV2 = "application/vnd.cirruslabs.tart.disk.v2"
  public static let asifOverlay = "application/vnd.cirruslabs.tart.disk.asif.overlay.v1"
  public static let nvram = "application/vnd.cirruslabs.tart.nvram.v1"
}

public enum TartAnnotation {
  public static let uncompressedDiskSize = "org.cirruslabs.tart.uncompressed-disk-size"
  public static let uncompressedSize = "org.cirruslabs.tart.uncompressed-size"
  public static let uncompressedContentDigest = "org.cirruslabs.tart.uncompressed-content-digest"
}

public struct AssembledImage: Codable {
  public var name: String
  public var reference: String
  public var digest: String
  public var directory: String
  public var assembledAt: String
  public var uncompressedDiskBytes: UInt64
  public var chunkCount: Int
  public var nvramBytes: Int
}

public enum AssemblyError: Error, CustomStringConvertible {
  case unsupported(String)
  case layout(String)
  case missingAnnotation(String)
  case config(String)
  case disk(String)

  public var description: String {
    switch self {
    case .unsupported(let message): return "unsupported image: \(message)"
    case .layout(let message): return "invalid tart image layout: \(message)"
    case .missingAnnotation(let name): return "missing layer annotation \(name)"
    case .config(let message): return "invalid VM config layer: \(message)"
    case .disk(let message): return "disk assembly failed: \(message)"
    }
  }
}

/// Materializes a tart-compatible OCI manifest into a local VM directory:
///
///     config.json   from the vnd.cirruslabs.tart.config.v1 layer
///     disk.img      concatenated, LZ4-decompressed disk.v2 chunks (sparse)
///     nvram.bin     from the vnd.cirruslabs.tart.nvram.v1 layer
///     manifest.json the resolved OCI manifest
///     source.json   where it came from
public final class ImageAssembler {
  public var log: (String) -> Void
  private let blobs: BlobSource

  public init(blobs: BlobSource, log: @escaping (String) -> Void = { message in
    FileHandle.standardError.write(Data((message + "\n").utf8))
  }) {
    self.blobs = blobs
    self.log = log
  }

  public func assemble(
    resolved: ResolvedImage, name: String, into directory: URL, force: Bool = false
  ) async throws -> AssembledImage {
    let layers = resolved.manifest.layers ?? []
    let configs = layers.filter { $0.mediaType == TartMediaType.config }
    let nvrams = layers.filter { $0.mediaType == TartMediaType.nvram }
    guard configs.count == 1 else {
      throw AssemblyError.layout("expected exactly one config layer, found \(configs.count)")
    }
    guard nvrams.count == 1 else {
      throw AssemblyError.layout("expected exactly one NVRAM layer, found \(nvrams.count)")
    }
    guard layers.first?.mediaType == TartMediaType.config,
          layers.last?.mediaType == TartMediaType.nvram else {
      throw AssemblyError.layout("layers must be ordered config, disk chunks, NVRAM")
    }
    let diskLayers = Array(layers.dropFirst().dropLast())
    guard !diskLayers.isEmpty else {
      throw AssemblyError.layout("no disk chunks")
    }
    if diskLayers.contains(where: { $0.mediaType == TartMediaType.asifOverlay }) {
      throw AssemblyError.unsupported("stacked ASIF overlays are not implemented yet")
    }
    guard diskLayers.allSatisfy({ $0.mediaType == TartMediaType.diskV2 }) else {
      let types = Set(diskLayers.map(\.mediaType)).sorted()
      throw AssemblyError.layout("unsupported disk layer media types: \(types.joined(separator: ", "))")
    }

    var chunks: [(descriptor: ImageManifest.Descriptor, size: UInt64, digest: Digest)] = []
    var total: UInt64 = 0
    for layer in diskLayers {
      guard let sizeText = layer.annotations?[TartAnnotation.uncompressedSize],
            let size = UInt64(sizeText) else {
        throw AssemblyError.missingAnnotation(TartAnnotation.uncompressedSize)
      }
      guard let digestText = layer.annotations?[TartAnnotation.uncompressedContentDigest],
            let digest = Digest(string: digestText) else {
        throw AssemblyError.missingAnnotation(TartAnnotation.uncompressedContentDigest)
      }
      chunks.append((layer, size, digest))
      total += size
    }
    if let declared = resolved.manifest.annotations?[TartAnnotation.uncompressedDiskSize],
       let declaredBytes = UInt64(declared), declaredBytes != total {
      // The chunks define the file; the annotation is informational in tart's
      // own puller. Warn instead of refusing an otherwise consistent image.
      log("warning: manifest declares \(declaredBytes) disk bytes, chunks add up to \(total)")
    }

    // Prepare the directory.
    if FileManager.default.fileExists(atPath: directory.path) {
      let contents = try FileManager.default.contentsOfDirectory(atPath: directory.path)
      guard force || contents.isEmpty else {
        throw AssemblyError.disk("\(directory.path) already exists (use --force to replace it)")
      }
      if force {
        try FileManager.default.removeItem(at: directory)
      }
    }
    try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)

    // Config layer: raw JSON, must look like a tart VM config.
    let configLayer = configs[0]
    let configData = try await fetch(configLayer, expected: nil)
    guard let configObject = try? JSONSerialization.jsonObject(with: configData) as? [String: Any] else {
      throw AssemblyError.config("config layer is not a JSON object")
    }
    let guestOS = configObject["os"] as? String ?? "darwin"
    var required = ["version", "arch", "cpuCount", "memorySize", "macAddress"]
    if guestOS == "darwin" {
      required += ["ecid", "hardwareModel"]
    }
    for key in required {
      guard configObject[key] != nil else {
        throw AssemblyError.config("missing \(key) for os=\(guestOS)")
      }
    }
    try configData.write(to: directory.appendingPathComponent("config.json"))

    // Disk: chunks are concatenated in order at increasing offsets.
    let diskURL = directory.appendingPathComponent("disk.img")
    if !FileManager.default.createFile(atPath: diskURL.path, contents: nil) {
      throw AssemblyError.disk("could not create \(diskURL.path)")
    }
    let disk = try FileHandle(forWritingTo: diskURL)
    defer { try? disk.close() }
    try disk.truncate(atOffset: total)

    var offset: UInt64 = 0
    for (index, chunk) in chunks.enumerated() {
      let started = MonotonicClock.now()
      let compressed = try await fetch(chunk.descriptor, expected: chunk.descriptor.size)
      guard let decompressed = try? (compressed as NSData).decompressed(using: .lz4) as Data else {
        throw AssemblyError.disk("chunk \(index) is not valid LZ4")
      }
      guard decompressed.count == chunk.size else {
        throw AssemblyError.disk(
          "chunk \(index) decompressed to \(decompressed.count) bytes, expected \(chunk.size)")
      }
      let actual = Digest.sha256(decompressed)
      guard actual == chunk.digest else {
        throw DigestError.mismatch(expected: chunk.digest, actual: actual)
      }
      try Self.writeSparse(decompressed, at: offset, to: disk)
      offset += chunk.size
      log(String(
        format: "disk chunk %d/%d: %.1f MiB at offset %.1f MiB (%.1fs)",
        index + 1, chunks.count, Double(chunk.size) / 1_048_576,
        Double(offset) / 1_048_576, MonotonicClock.now() - started))
    }
    guard offset == total else {
      throw AssemblyError.disk("wrote \(offset) bytes, expected \(total)")
    }
    try disk.truncate(atOffset: total)
    try disk.synchronize()

    // NVRAM.
    let nvramLayer = nvrams[0]
    let nvram = try await fetch(nvramLayer, expected: nvramLayer.size)
    try nvram.write(to: directory.appendingPathComponent("nvram.bin"))

    try resolved.manifestBytes.write(to: directory.appendingPathComponent("manifest.json"))

    let result = AssembledImage(
      name: name,
      reference: resolved.reference.description,
      digest: resolved.digest.string,
      directory: directory.path,
      assembledAt: ISO8601DateFormatter.pacaOCI.string(from: Date()),
      uncompressedDiskBytes: total,
      chunkCount: chunks.count,
      nvramBytes: nvram.count)
    let encoder = JSONEncoder()
    encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
    try encoder.encode(result).write(to: directory.appendingPathComponent("source.json"))
    return result
  }

  private func fetch(_ descriptor: ImageManifest.Descriptor, expected: Int?) async throws -> Data {
    guard let digest = Digest(string: descriptor.digest) else {
      throw AssemblyError.layout("bad layer digest \(descriptor.digest)")
    }
    let data = try await blobs.blob(digest: digest, size: expected ?? descriptor.size)
    guard Digest.sha256(data) == digest else {
      throw DigestError.mismatch(expected: digest, actual: Digest.sha256(data))
    }
    if let expected, expected > 0, data.count != expected {
      throw AssemblyError.layout(
        "blob \(digest) is \(data.count) bytes, expected \(expected)")
    }
    return data
  }

  /// Writes `data` at `offset`, skipping all-zero 1 MiB blocks so the disk stays
  /// sparse. APFS (and every tart image) is mostly holes.
  static func writeSparse(_ data: Data, at offset: UInt64, to handle: FileHandle) throws {
    let blockSize = 1 << 20
    let zeros = [UInt8](repeating: 0, count: blockSize)
    var position = offset
    var failure: Error?

    data.withUnsafeBytes { (raw: UnsafeRawBufferPointer) in
      guard let base = raw.baseAddress else { return }
      var index = 0
      while index < raw.count {
        let count = Swift.min(blockSize, raw.count - index)
        let isZero = zeros.withUnsafeBytes { zeroPointer in
          memcmp(base + index, zeroPointer.baseAddress!, count) == 0
        }
        if !isZero {
          do {
            try handle.seek(toOffset: position)
            try handle.write(contentsOf: Data(bytes: base + index, count: count))
          } catch {
            failure = error
            return
          }
        }
        position += UInt64(count)
        index += count
      }
    }
    if let failure { throw failure }
  }
}

enum MonotonicClock {
  static func now() -> Double {
    Double(DispatchTime.now().uptimeNanoseconds) / 1_000_000_000
  }
}

extension ISO8601DateFormatter {
  public static let pacaOCI: ISO8601DateFormatter = {
    let formatter = ISO8601DateFormatter()
    formatter.formatOptions = [.withInternetDateTime]
    return formatter
  }()
}
