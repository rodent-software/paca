import XCTest

@testable import PacaOCI

final class UnpackTests: XCTestCase {
  func testWhiteoutsAndOpaqueDirectories() throws {
    let base = FileManager.default.temporaryDirectory
      .appendingPathComponent("paca-unpack-\(UUID().uuidString)", isDirectory: true)
    let rootfs = base.appendingPathComponent("rootfs", isDirectory: true)
    try FileManager.default.createDirectory(at: rootfs, withIntermediateDirectories: true)
    defer { try? FileManager.default.removeItem(at: base) }

    let lower = base.appendingPathComponent("lower", isDirectory: true)
    try write("keep", to: lower.appendingPathComponent("dir/keep"))
    try write("gone", to: lower.appendingPathComponent("dir/white"))
    try write("lower", to: lower.appendingPathComponent("opaque/lower"))
    try ImageUnpacker.applyLayer(
      try archive(lower), mediaType: "application/vnd.oci.image.layer.v1.tar", to: rootfs)

    let upper = base.appendingPathComponent("upper", isDirectory: true)
    try write("new", to: upper.appendingPathComponent("dir/new"))
    try write("", to: upper.appendingPathComponent("dir/.wh.white"))
    try write("upper", to: upper.appendingPathComponent("opaque/upper"))
    try write("", to: upper.appendingPathComponent("opaque/.wh..wh..opq"))
    try ImageUnpacker.applyLayer(
      try archive(upper), mediaType: "application/vnd.oci.image.layer.v1.tar", to: rootfs)

    func contents(_ path: String) -> String? {
      try? String(contentsOf: rootfs.appendingPathComponent(path), encoding: .utf8)
    }
    XCTAssertEqual(contents("dir/keep"), "keep")
    XCTAssertNil(contents("dir/white"))
    XCTAssertEqual(contents("dir/new"), "new")
    XCTAssertNil(contents("opaque/lower"))
    XCTAssertEqual(contents("opaque/upper"), "upper")
    XCTAssertFalse(FileManager.default.fileExists(
      atPath: rootfs.appendingPathComponent("dir/.wh.white").path))
    XCTAssertFalse(FileManager.default.fileExists(
      atPath: rootfs.appendingPathComponent("opaque/.wh..wh..opq").path))
  }

  private func write(_ text: String, to url: URL) throws {
    try FileManager.default.createDirectory(
      at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
    try Data(text.utf8).write(to: url)
  }

  private func archive(_ directory: URL) throws -> Data {
    let file = directory.deletingLastPathComponent()
      .appendingPathComponent("\(directory.lastPathComponent).tar")
    let process = Process()
    process.executableURL = URL(fileURLWithPath: "/usr/bin/tar")
    process.arguments = ["-cf", file.path, "-C", directory.path, "."]
    try process.run()
    process.waitUntilExit()
    XCTAssertEqual(process.terminationStatus, 0)
    return try Data(contentsOf: file)
  }
}
