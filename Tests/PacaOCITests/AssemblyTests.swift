import Foundation
import XCTest

@testable import PacaOCI

final class MemoryBlobSource: BlobSource {
  var blobs: [Digest: Data] = [:]

  func blob(digest: Digest, size: Int) async throws -> Data {
    guard let data = blobs[digest] else {
      throw AssemblyError.layout("missing test blob \(digest)")
    }
    return data
  }
}

final class AssemblyTests: XCTestCase {
  var root: URL!

  override func setUpWithError() throws {
    root = FileManager.default.temporaryDirectory
      .appendingPathComponent("paca-assemble-\(UUID().uuidString)", isDirectory: true)
  }

  override func tearDownWithError() throws {
    try? FileManager.default.removeItem(at: root)
  }

  struct Fixture {
    var resolved: ResolvedImage
    var blobs: MemoryBlobSource
    var configJSON: Data
    var nvram: Data
    var diskChunks: [Data]
  }

  /// Builds a minimal but structurally valid tart image: config layer, two
  /// LZ4 disk chunks (the first mostly holes), NVRAM layer.
  func makeFixture(
    overlayMediaType: String? = nil,
    corruptUncompressedDigest: Bool = false,
    configJSON: Data? = nil
  ) throws -> Fixture {
    let config = configJSON ?? Data("""
      {"version":1,"os":"darwin","arch":"arm64","cpuCount":2,"cpuCountMin":2,\
      "memorySize":4294967296,"memorySizeMin":4294967296,\
      "macAddress":"9e:df:0d:1a:6f:d2","diskFormat":"raw",\
      "ecid":"ZWNpZA==","hardwareModel":"aGFyZHdhcmU="}
      """.utf8)

    var chunk1 = Data(count: 64 * 1024)
    for index in 0..<4096 { chunk1[index] = 0xAB }
    var chunk2 = Data(count: 32 * 1024)
    for index in 0..<chunk2.count { chunk2[index] = UInt8(index % 251) }

    let nvram = Data((0..<8192).map { UInt8($0 % 253) })
    let chunks = [chunk1, chunk2]

    let configDigest = Digest.sha256(config)
    let nvramDigest = Digest.sha256(nvram)
    let compressed = try chunks.map { chunk -> Data in
      guard let result = try (chunk as NSData).compressed(using: .lz4) as Data? else {
        throw AssemblyError.disk("test fixture could not compress")
      }
      return result
    }

    var blobs = MemoryBlobSource()
    blobs.blobs[configDigest] = config
    blobs.blobs[nvramDigest] = nvram

    var layers: [ImageManifest.Descriptor] = [
      .init(mediaType: TartMediaType.config, digest: configDigest.string, size: config.count)
    ]
    for (index, chunk) in chunks.enumerated() {
      let data = compressed[index]
      let digest = Digest.sha256(data)
      blobs.blobs[digest] = data
      var uncompressedDigest = Digest.sha256(chunk)
      if corruptUncompressedDigest && index == 0 {
        uncompressedDigest = Digest.sha256(Data("not the chunk".utf8))
      }
      layers.append(
        ImageManifest.Descriptor(
          mediaType: overlayMediaType ?? TartMediaType.diskV2,
          digest: digest.string, size: data.count,
          annotations: [
            TartAnnotation.uncompressedSize: String(chunk.count),
            TartAnnotation.uncompressedContentDigest: uncompressedDigest.string,
          ]))
    }
    layers.append(
      ImageManifest.Descriptor(
        mediaType: TartMediaType.nvram, digest: nvramDigest.string, size: nvram.count))

    let manifest = ImageManifest(
      schemaVersion: 2,
      mediaType: "application/vnd.oci.image.manifest.v1+json",
      config: .init(mediaType: "application/vnd.oci.image.config.v1+json",
                    digest: configDigest.string, size: config.count),
      layers: layers,
      annotations: [TartAnnotation.uncompressedDiskSize: String(chunks.reduce(0) { $0 + $1.count })])

    let manifestBytes = try JSONEncoder().encode(manifest)
    let reference = try Reference.parse("ghcr.io/example/test:latest")
    let resolved = ResolvedImage(
      reference: reference, platform: nil,
      mediaType: "application/vnd.oci.image.manifest.v1+json",
      digest: Digest.sha256(manifestBytes), manifest: manifest, manifestBytes: manifestBytes,
      indexDigest: nil)
    return Fixture(
      resolved: resolved, blobs: blobs, configJSON: config, nvram: nvram, diskChunks: chunks)
  }

  func testAssemblesTartImage() async throws {
    let fixture = try makeFixture()
    let directory = root.appendingPathComponent("test-image", isDirectory: true)
    let assembler = ImageAssembler(blobs: fixture.blobs, log: { _ in })
    let result = try await assembler.assemble(
      resolved: fixture.resolved, name: "test-image", into: directory)

    XCTAssertEqual(result.name, "test-image")
    XCTAssertEqual(result.chunkCount, 2)
    XCTAssertEqual(result.uncompressedDiskBytes, UInt64(fixture.diskChunks.reduce(0) { $0 + $1.count }))
    XCTAssertEqual(result.nvramBytes, fixture.nvram.count)

    let disk = try Data(contentsOf: directory.appendingPathComponent("disk.img"))
    XCTAssertEqual(disk.count, fixture.diskChunks.reduce(0) { $0 + $1.count })
    XCTAssertEqual(Array(disk[0..<4096]), Array(repeating: 0xAB, count: 4096))
    XCTAssertTrue(disk[4096..<(64 * 1024)].allSatisfy { $0 == 0 })
    XCTAssertEqual(
      Array(disk[(64 * 1024)..<(96 * 1024)]), Array(fixture.diskChunks[1]))

    XCTAssertEqual(
      try Data(contentsOf: directory.appendingPathComponent("config.json")), fixture.configJSON)
    XCTAssertEqual(
      try Data(contentsOf: directory.appendingPathComponent("nvram.bin")), fixture.nvram)
    XCTAssertTrue(FileManager.default.fileExists(
      atPath: directory.appendingPathComponent("manifest.json").path))

    let source = try JSONDecoder().decode(
      AssembledImage.self,
      from: try Data(contentsOf: directory.appendingPathComponent("source.json")))
    XCTAssertEqual(source.reference, "ghcr.io/example/test:latest")
    XCTAssertEqual(source.digest, fixture.resolved.digest.string)
  }

  func testRefusesExistingDirectoryWithoutForce() async throws {
    let fixture = try makeFixture()
    let directory = root.appendingPathComponent("exists", isDirectory: true)
    try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
    try Data("keep".utf8).write(to: directory.appendingPathComponent("file"))
    let assembler = ImageAssembler(blobs: fixture.blobs, log: { _ in })
    do {
      _ = try await assembler.assemble(
        resolved: fixture.resolved, name: "exists", into: directory)
      XCTFail("should refuse a non-empty directory")
    } catch {
      XCTAssertTrue("\(error)".contains("already exists"))
    }
  }

  func testForceReplacesExistingDirectory() async throws {
    let fixture = try makeFixture()
    let directory = root.appendingPathComponent("replace", isDirectory: true)
    try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
    try Data("old".utf8).write(to: directory.appendingPathComponent("stale"))
    let assembler = ImageAssembler(blobs: fixture.blobs, log: { _ in })
    _ = try await assembler.assemble(
      resolved: fixture.resolved, name: "replace", into: directory, force: true)
    XCTAssertFalse(FileManager.default.fileExists(
      atPath: directory.appendingPathComponent("stale").path))
    XCTAssertTrue(FileManager.default.fileExists(
      atPath: directory.appendingPathComponent("disk.img").path))
  }

  func testRejectsUnsupportedOverlayMediaType() async throws {
    let fixture = try makeFixture(overlayMediaType: TartMediaType.asifOverlay)
    let assembler = ImageAssembler(blobs: fixture.blobs, log: { _ in })
    do {
      _ = try await assembler.assemble(
        resolved: fixture.resolved, name: "overlay",
        into: root.appendingPathComponent("overlay", isDirectory: true))
      XCTFail("should reject ASIF overlays")
    } catch {
      XCTAssertTrue("\(error)".contains("ASIF"))
    }
  }

  func testRejectsWrongUncompressedDigest() async throws {
    let fixture = try makeFixture(corruptUncompressedDigest: true)
    let assembler = ImageAssembler(blobs: fixture.blobs, log: { _ in })
    do {
      _ = try await assembler.assemble(
        resolved: fixture.resolved, name: "bad",
        into: root.appendingPathComponent("bad", isDirectory: true))
      XCTFail("should reject a chunk whose uncompressed digest does not match")
    } catch {
      XCTAssertTrue("\(error)".contains("digest mismatch"))
    }
  }

  func testRejectsConfigWithoutRequiredKeys() async throws {
    let fixture = try makeFixture(
      configJSON: Data(#"{"version":1,"cpuCount":2}"#.utf8))
    let assembler = ImageAssembler(blobs: fixture.blobs, log: { _ in })
    do {
      _ = try await assembler.assemble(
        resolved: fixture.resolved, name: "bad-config",
        into: root.appendingPathComponent("bad-config", isDirectory: true))
      XCTFail("should reject a config without hardwareModel/ecid")
    } catch {
      XCTAssertTrue("\(error)".contains("invalid VM config"))
    }
  }
}

final class ImageNameTests: XCTestCase {
  func testDefaultNameSanitizes() throws {
    let reference = try Reference.parse("ghcr.io/cirruslabs/macos-tahoe-base:latest")
    let name = ImageNaming.defaultName(for: reference)
    XCTAssertEqual(name, "macos-tahoe-base-latest")
  }
}
