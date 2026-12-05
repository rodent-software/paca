import Foundation

/// Extracts a Linux OCI image's root filesystem onto the host, applying layers
/// in order and honouring whiteouts. It is for building a chroot/job root, not
/// for running the image directly.
public struct UnpackedImage: Codable, Equatable {
  public var name: String
  public var reference: String
  public var digest: String
  public var platform: String
  public var directory: String
  public var layers: [String]
  public var configDigest: String?
  public var bytes: UInt64
  public var unpackedAt: String
}

public enum ImageUnpacker {
  struct Config: Decodable {
    var architecture: String?
    var os: String?
  }

  /// Unpacks `resolved` into `directory`. The directory is the rootfs; it is
  /// replaced when `force` is set. Layer blobs are verified and cached in
  /// `store`.
  public static func unpack(
    resolved: ResolvedImage,
    name: String,
    into directory: URL,
    remote: RegistryClient,
    store: ContentStore,
    force: Bool = false,
    log: (String) -> Void = { _ in }
  ) async throws -> UnpackedImage {
    let manager = FileManager.default
    if manager.fileExists(atPath: directory.path) {
      guard force else {
        throw RegistryError.invalidManifest(
          "rootfs \(directory.path) already exists; use --force to replace it")
      }
      try manager.removeItem(at: directory)
    }
    try manager.createDirectory(at: directory, withIntermediateDirectories: true)

    if let platform = resolved.platform {
      let expectedOS = platform.os
      let expectedArch = platform.architecture
      if let config = resolved.manifest.config {
        let digest = try Digest(string: config.digest).unwrap(
          or: RegistryError.invalidManifest("bad config digest \(config.digest)"))
        let data = try await fetch(digest, descriptor: config, remote: remote, store: store)
        if let decoded = try? JSONDecoder().decode(Config.self, from: data),
           let os = decoded.os, let arch = decoded.architecture {
          guard os == expectedOS, arch == expectedArch else {
            throw RegistryError.invalidManifest(
              "config is \(os)/\(arch), requested \(platform)")
          }
        }
      }
    }

    var layers: [String] = []
    var bytes: UInt64 = 0
    for (index, descriptor) in (resolved.manifest.layers ?? []).enumerated() {
      guard let digest = Digest(string: descriptor.digest) else {
        throw RegistryError.invalidManifest("bad layer digest \(descriptor.digest)")
      }
      let data = try await fetch(digest, descriptor: descriptor, remote: remote, store: store)
      bytes += UInt64(data.count)
      try applyLayer(data, mediaType: descriptor.mediaType, to: directory)
      layers.append(digest.string)
      log("layer \(index + 1)/\(resolved.manifest.layers?.count ?? 0) \(digest)")
    }

    let configDigest = resolved.manifest.config?.digest
    return UnpackedImage(
      name: name, reference: resolved.reference.description,
      digest: resolved.digest.string,
      platform: resolved.platform?.description ?? "unknown",
      directory: directory.path, layers: layers, configDigest: configDigest,
      bytes: bytes,
      unpackedAt: ISO8601DateFormatter().string(from: Date()))
  }

  private static func fetch(
    _ digest: Digest, descriptor: ImageManifest.Descriptor,
    remote: RegistryClient, store: ContentStore
  ) async throws -> Data {
    if let cached = try store.data(digest) { return cached }
    let data = try await remote.fetchBlob(
      digest, expectedSize: descriptor.size > 0 ? descriptor.size : nil)
    _ = try store.put(data, expecting: digest)
    return data
  }

  /// Extract into a layer directory, apply whiteouts, then merge. Extracting
  /// into a staging directory keeps same-layer files from being deleted by an
  /// opaque marker.
  static func applyLayer(_ data: Data, mediaType: String, to rootfs: URL) throws {
    let manager = FileManager.default
    let staging = manager.temporaryDirectory.appendingPathComponent(
      "paca-layer-\(UUID().uuidString)", isDirectory: true)
    try manager.createDirectory(at: staging, withIntermediateDirectories: true)
    defer { try? manager.removeItem(at: staging) }

    let archive = staging.appendingPathComponent("layer.tar")
    try data.write(to: archive)

    var args = ["-xf", archive.path, "-C", staging.appendingPathComponent("root").path]
    let layerRoot = staging.appendingPathComponent("root", isDirectory: true)
    try manager.createDirectory(at: layerRoot, withIntermediateDirectories: true)
    if mediaType.contains("zstd") { args.insert("--zstd", at: 0) }
    try runTar(args)

    try processWhiteouts(in: layerRoot, rootfs: rootfs)
    try merge(layerRoot, into: rootfs)
  }

  static func processWhiteouts(in layer: URL, rootfs: URL) throws {
    let manager = FileManager.default
    guard let walker = manager.enumerator(
      at: layer, includingPropertiesForKeys: nil,
      options: [.skipsPackageDescendants]) else { return }
    var markers: [URL] = []
    for case let entry as URL in walker {
      if entry.lastPathComponent.hasPrefix(".wh.") {
        markers.append(entry)
      }
    }
    for marker in markers {
      let name = marker.lastPathComponent
      let parent = marker.deletingLastPathComponent()
      let relative = relativePath(parent, under: layer)
      let parentTarget = relative.isEmpty
        ? rootfs : rootfs.appendingPathComponent(relative)
      if name == ".wh..wh..opq" {
        let contents = (try? manager.contentsOfDirectory(
          at: parentTarget, includingPropertiesForKeys: nil)) ?? []
        for item in contents { try? manager.removeItem(at: item) }
      } else {
        try? manager.removeItem(
          at: parentTarget.appendingPathComponent(String(name.dropFirst(4))))
      }
      try? manager.removeItem(at: marker)
    }
  }

  /// Relative path of `url` under `base`, resolving /var vs /private/var.
  static func relativePath(_ url: URL, under base: URL) -> String {
    let baseComponents = base.resolvingSymlinksInPath().pathComponents
    let components = url.resolvingSymlinksInPath().pathComponents
    guard components.starts(with: baseComponents) else { return "" }
    return components.dropFirst(baseComponents.count).joined(separator: "/")
  }

  static func merge(_ layer: URL, into rootfs: URL) throws {
    // ditto merges and preserves modes/symlinks on macOS. Fall back to cp for
    // environments without it (the tests use temporary trees).
    let ditto = Process()
    ditto.executableURL = URL(fileURLWithPath: "/usr/bin/ditto")
    ditto.arguments = [layer.path, rootfs.path]
    ditto.standardOutput = FileHandle.nullDevice
    ditto.standardError = FileHandle.nullDevice
    do { try ditto.run() } catch { ditto.waitUntilExit() }
    ditto.waitUntilExit()
    if ditto.terminationStatus == 0 { return }

    let cp = Process()
    cp.executableURL = URL(fileURLWithPath: "/bin/cp")
    cp.arguments = ["-R", layer.path + "/.", rootfs.path]
    cp.standardOutput = FileHandle.nullDevice
    cp.standardError = FileHandle.nullDevice
    try cp.run()
    cp.waitUntilExit()
    guard cp.terminationStatus == 0 else {
      throw RegistryError.invalidManifest("could not merge layer into rootfs")
    }
  }

  static func runTar(_ args: [String]) throws {
    let process = Process()
    process.executableURL = URL(fileURLWithPath: "/usr/bin/tar")
    process.arguments = args
    let err = Pipe()
    process.standardError = err
    try process.run()
    let data = err.fileHandleForReading.readDataToEndOfFile()
    process.waitUntilExit()
    guard process.terminationStatus == 0 else {
      throw RegistryError.invalidManifest(
        "tar failed: " + (String(data: data, encoding: .utf8) ?? ""))
    }
  }
}

private extension Optional {
  func unwrap(or error: @autoclosure () -> Error) throws -> Wrapped {
    guard let self else { throw error() }
    return self
  }
}
