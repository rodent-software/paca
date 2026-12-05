import Foundation
import XCTest

@testable import PacaProtocol
@testable import PacaRuntime
@testable import PacaSupport

final class GuestConfigTests: XCTestCase {
  let darwinJSON = """
    {
      "version": 1,
      "os": "darwin",
      "arch": "arm64",
      "cpuCount": 4,
      "cpuCountMin": 2,
      "memorySize": 8589934592,
      "memorySizeMin": 4294967296,
      "macAddress": "9e:df:0d:1a:6f:d2",
      "display": {"width": 1024, "height": 768},
      "diskFormat": "raw",
      "ecid": "ZWNpZA==",
      "hardwareModel": "aGFyZHdhcmU="
    }
    """

  let linuxJSON = """
    {
      "version": 1,
      "os": "linux",
      "arch": "arm64",
      "cpuCount": 4,
      "cpuCountMin": 2,
      "memorySize": 4294967296,
      "memorySizeMin": 4294967296,
      "macAddress": "9e:df:0d:1a:6f:d2",
      "diskFormat": "raw",
      "machineIdentifier": "bWFjaGluZQ=="
    }
    """

  func testDecodesDarwinConfig() throws {
    let config = try JSONDecoder().decode(GuestConfig.self, from: Data(darwinJSON.utf8))
    XCTAssertTrue(config.isMacOS)
    XCTAssertEqual(config.cpuCount, 4)
    XCTAssertEqual(config.memorySize, 8_589_934_592)
    XCTAssertEqual(config.ecid, "ZWNpZA==")
    XCTAssertNil(config.machineIdentifier)
  }

  func testDecodesLinuxConfig() throws {
    let config = try JSONDecoder().decode(GuestConfig.self, from: Data(linuxJSON.utf8))
    XCTAssertFalse(config.isMacOS)
    XCTAssertEqual(config.machineIdentifier, "bWFjaGluZQ==")
    XCTAssertNil(config.ecid)
  }

  func testLoadAndSaveRoundTrip() throws {
    let directory = FileManager.default.temporaryDirectory
      .appendingPathComponent("paca-config-\(UUID().uuidString)", isDirectory: true)
    try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
    defer { try? FileManager.default.removeItem(at: directory) }
    try Data(linuxJSON.utf8).write(to: directory.appendingPathComponent("config.json"))

    var config = try GuestConfig.load(from: directory)
    config.macAddress = "02:11:22:33:44:55"
    try config.save(to: directory)

    let reloaded = try GuestConfig.load(from: directory)
    XCTAssertEqual(reloaded.macAddress, "02:11:22:33:44:55")
    XCTAssertEqual(reloaded.memorySize, config.memorySize)
    XCTAssertEqual(reloaded.machineIdentifier, config.machineIdentifier)
  }

  func testMissingConfigFileThrows() {
    let directory = FileManager.default.temporaryDirectory
      .appendingPathComponent("paca-missing-\(UUID().uuidString)", isDirectory: true)
    XCTAssertThrowsError(try GuestConfig.load(from: directory))
  }

  func testUnknownKeysAreIgnored() throws {
    let json = """
      {"os":"linux","cpuCount":2,"memorySize":1073741824,"macAddress":"9e:df:0d:1a:6f:d2",
       "futureKey":{"nested":true}}
      """
    let config = try JSONDecoder().decode(GuestConfig.self, from: Data(json.utf8))
    XCTAssertEqual(config.cpuCount, 2)
  }
}

final class MACAddressTests: XCTestCase {
  func testGeneratedAddressIsUnicastAndLocal() {
    for _ in 0..<100 {
      let address = MACAddress.randomLocallyAdministered()
      XCTAssertTrue(MACAddress.isValidLocallyAdministered(address), address)
      XCTAssertEqual(address.count, 17)
    }
  }

  func testRejectsUnicastUniversalAndGarbage() {
    XCTAssertFalse(MACAddress.isValidLocallyAdministered("00:11:22:33:44:55"))
    XCTAssertFalse(MACAddress.isValidLocallyAdministered("not-a-mac"))
    XCTAssertFalse(MACAddress.isValidLocallyAdministered("02:11:22:33:44"))
  }
}

final class GuestNetworkTests: XCTestCase {
  let leases = """
    {
      name=first
      ip_address=192.168.64.10
      hw_address=1,02:11:22:33:44:55
      identifier=1,02:11:22:33:44:55
      lease=0x1
    }
    {
      name=other
      ip_address=192.168.64.11
      hw_address=1,02:aa:bb:cc:dd:ee
      identifier=1,02:aa:bb:cc:dd:ee
      lease=0x2
    }
    {
      name=newest
      ip_address=192.168.64.12
      hw_address=1,02:11:22:33:44:55
      identifier=1,02:11:22:33:44:55
      lease=0x3
    }
    """

  func testFindsNewestLeaseForMAC() {
    let address = GuestNetwork.parseLease(leases, mac: "02:11:22:33:44:55")
    XCTAssertEqual(address, "192.168.64.12")
  }

  func testReturnsNilForUnknownMAC() {
    XCTAssertNil(GuestNetwork.parseLease(leases, mac: "02:00:00:00:00:01"))
  }

  func testNormalizesMACBeforeMatching() {
    XCTAssertEqual(
      GuestNetwork.parseLease(leases, mac: "02AA:BB:CC:DD:EE"), "192.168.64.11")
  }
}

final class SSHQuoteTests: XCTestCase {
  func testQuotesSimpleArgument() {
    XCTAssertEqual(SSHRunner.shellQuote("uname"), "'uname'")
  }

  func testEscapesSingleQuotes() {
    XCTAssertEqual(
      SSHRunner.shellQuote("it's"), "'it'\\''s'")
  }

  func testQuotesShellMetacharacters() {
    XCTAssertEqual(
      SSHRunner.shellQuote("echo $HOME; rm -rf /"),
      "'echo $HOME; rm -rf /'")
  }
}

final class ImagePreparationTests: XCTestCase {
  func testLaunchdPlistCarriesLabelAndPort() {
    let plist = ImagePreparation.launchdPlist(port: 9090)
    XCTAssertTrue(plist.contains("<string>dev.paca.agent</string>"))
    XCTAssertTrue(plist.contains("<string>9090</string>"))
    XCTAssertTrue(plist.contains("<key>RunAtLoad</key>"))
    XCTAssertTrue(plist.contains(ImagePreparation.agentDestination))
  }

  func testMarkerRoundTrip() throws {
    let directory = FileManager.default.temporaryDirectory
      .appendingPathComponent("paca-marker-\(UUID().uuidString)", isDirectory: true)
    try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
    defer { try? FileManager.default.removeItem(at: directory) }

    XCTAssertNil(ImagePreparation.marker(in: directory))
    let marker = PreparedAgent(
      protocolVersion: 1, port: 8080, user: "root", installedAt: "now",
      agentPath: "/usr/local/bin/paca-agent", guestOS: "darwin")
    try JSONEncoder().encode(marker).write(
      to: directory.appendingPathComponent(ImagePreparation.markerName))
    let loaded = try XCTUnwrap(ImagePreparation.marker(in: directory))
    XCTAssertEqual(loaded.port, 8080)
    XCTAssertEqual(loaded.user, "root")
    XCTAssertEqual(loaded.protocolVersion, 1)
  }
}

final class RunIDTests: XCTestCase {
  func testRunIDIsFilesystemSafe() {
    let id = RunSession.runID()
    XCTAssertTrue(id.allSatisfy { $0.isLetter || $0.isNumber || $0 == "-" }, id)
    XCTAssertEqual(id.count, "yyyyMMdd-HHmmss".count + 7)
  }
}

final class RunStateTests: XCTestCase {
  func testRoundTripAndNameValidation() throws {
    let directory = FileManager.default.temporaryDirectory
      .appendingPathComponent("paca-runstate-\(UUID().uuidString)", isDirectory: true)
    try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
    defer { try? FileManager.default.removeItem(at: directory) }

    let state = RunState(
      name: "test-run", image: "macos", imageDirectory: "/images/macos",
      runDirectory: directory.path, createdAt: "now", pid: 1,
      macAddress: "02:11:22:33:44:55", agentPort: 8080)
    try state.save()
    let loaded = try RunState.load(from: directory)
    XCTAssertEqual(loaded, state)
    XCTAssertEqual(loaded.controlSocketPath, directory.appendingPathComponent("control.sock").path)
    XCTAssertEqual(loaded.readyPath, directory.appendingPathComponent("agent.ready").path)

    XCTAssertTrue(RunState.isValidName("a-b_c.1"))
    XCTAssertFalse(RunState.isValidName(""))
    XCTAssertFalse(RunState.isValidName("has space"))
    XCTAssertFalse(RunState.isValidName(String(repeating: "a", count: 65)))
  }

  func testAliveCheck() {
    let selfState = RunState(
      name: "x", image: "i", imageDirectory: "/", runDirectory: "/tmp/x", createdAt: "now",
      pid: getpid(), macAddress: "02:11:22:33:44:55", agentPort: 8080)
    XCTAssertTrue(selfState.isAlive)
    let deadState = RunState(
      name: "x", image: "i", imageDirectory: "/", runDirectory: "/tmp/x", createdAt: "now",
      pid: 999_999, macAddress: "02:11:22:33:44:55", agentPort: 8080)
    XCTAssertFalse(deadState.isAlive)
  }

  func testListSkipsDirectoriesWithoutState() throws {
    let home = FileManager.default.temporaryDirectory
      .appendingPathComponent("paca-home-\(UUID().uuidString)", isDirectory: true)
    let runs = home.appendingPathComponent("runs", isDirectory: true)
    try FileManager.default.createDirectory(
      at: runs.appendingPathComponent("good", isDirectory: true), withIntermediateDirectories: true)
    try FileManager.default.createDirectory(
      at: runs.appendingPathComponent("empty", isDirectory: true), withIntermediateDirectories: true)
    defer { try? FileManager.default.removeItem(at: home) }

    let state = RunState(
      name: "good", image: "macos", imageDirectory: "/i",
      runDirectory: runs.appendingPathComponent("good").path, createdAt: "now", pid: 1,
      macAddress: "02:11:22:33:44:55", agentPort: 8080)
    try state.save()
    let listed = try RunState.list(home: home)
    XCTAssertEqual(listed.map(\.1.name), ["good"])
  }
}

final class UnixSocketTests: XCTestCase {
  func testFrameExchangeOverUnixSocket() throws {
    // macOS limits unix socket paths to ~104 bytes, so keep this one short.
    let path = "/tmp/paca-sock-\(UUID().uuidString.prefix(8)).sock"
    defer { try? FileManager.default.removeItem(atPath: path) }

    let listener = try UnixListener(path: path)
    let served = expectation(description: "server handled one request")
    DispatchQueue.global().async {
      defer { served.fulfill() }
      guard let descriptor = try? listener.accept() else { return }
      let socket = FrameSocket(fd: descriptor)
      defer { socket.close() }
      guard let request = try? socket.readFrame() else { return }
      XCTAssertEqual(request.type, .status)
      try? socket.writeJSON(
        .status,
        StatusMessage(
          name: "sock", image: "macos", pid: getpid(), agentPort: 8080,
          running: true, ready: true))
    }

    let descriptor = try UnixSocket.connect(path: path, timeout: 2)
    let client = FrameSocket(fd: descriptor)
    defer { client.close() }
    try client.writeFrame(Frame(type: .status))
    let (type, status) = try client.readPayload(StatusMessage.self)
    XCTAssertEqual(type, .status)
    XCTAssertEqual(status.name, "sock")
    wait(for: [served], timeout: 5)
    listener.close()
  }
}

final class GuestNetworkAddressTests: XCTestCase {
  func testStaticAddressIsDeterministicAndInReservedRange() {
    let first = GuestNetwork.staticAddress(seed: "run:alpha")
    XCTAssertEqual(first, GuestNetwork.staticAddress(seed: "run:alpha"))
    XCTAssertTrue(first.hasPrefix("192.168.64."))
    let octet = Int(first.split(separator: ".")[3]) ?? 0
    XCTAssertTrue((200...250).contains(octet), "got \(first)")
  }

  func testStaticAddressDiffersBySeed() {
    XCTAssertNotEqual(
      GuestNetwork.staticAddress(seed: "run:alpha"),
      GuestNetwork.staticAddress(seed: "run:beta"))
  }
}

final class ShareSpecTests: XCTestCase {
  func testDefaultTagAndMountPoint() throws {
    let dir = FileManager.default.temporaryDirectory.path
    let share = try ShareSpec.parse(dir)
    XCTAssertEqual(share.hostPath, dir)
    XCTAssertEqual(share.tag, dir.split(separator: "/").last.map(String.init) ?? "")
    XCTAssertEqual(share.mountPoint, "/Volumes/paca/\(share.tag)")
    XCTAssertFalse(share.readOnly)
  }

  func testExplicitTagAndReadOnly() throws {
    let dir = FileManager.default.temporaryDirectory.path
    let share = try ShareSpec.parse("\(dir):src:ro")
    XCTAssertEqual(share.tag, "src")
    XCTAssertEqual(share.mountPoint, "/Volumes/paca/src")
    XCTAssertTrue(share.readOnly)
  }

  func testEmptyTagFallsBackToDirectoryName() throws {
    let dir = FileManager.default.temporaryDirectory.path
    let share = try ShareSpec.parse("\(dir)::ro")
    XCTAssertEqual(share.tag, dir.split(separator: "/").last.map(String.init) ?? "")
    XCTAssertTrue(share.readOnly)
  }

  func testRejectsRelativePath() {
    XCTAssertThrowsError(try ShareSpec.parse("relative/path"))
  }

  func testRejectsInvalidTag() {
    let dir = FileManager.default.temporaryDirectory.path
    XCTAssertThrowsError(try ShareSpec.parse("\(dir):bad tag"))
  }

  func testCustomGuestMountPoint() throws {
    let dir = FileManager.default.temporaryDirectory.path
    let share = try ShareSpec.parse("\(dir):workspace:/workspace")
    XCTAssertEqual(share.tag, "workspace")
    XCTAssertEqual(share.mountPoint, "/workspace")
    XCTAssertFalse(share.readOnly)

    let readonly = try ShareSpec.parse("\(dir):cache:/cache:ro")
    XCTAssertEqual(readonly.tag, "cache")
    XCTAssertEqual(readonly.mountPoint, "/cache")
    XCTAssertTrue(readonly.readOnly)
  }

  func testCustomGuestMountPointWithoutTag() throws {
    let dir = FileManager.default.temporaryDirectory.path
    let share = try ShareSpec.parse("\(dir):/run/vole")
    XCTAssertEqual(share.mountPoint, "/run/vole")
    XCTAssertFalse(share.tag.isEmpty)
  }

  func testRejectsBadGuestMountPoint() {
    let dir = FileManager.default.temporaryDirectory.path
    XCTAssertThrowsError(try ShareSpec.parse("\(dir):workspace:relative"))
    XCTAssertThrowsError(try ShareSpec.parse("\(dir):workspace:/workspace/../etc"))
    XCTAssertThrowsError(try ShareSpec.parse("\(dir):workspace:/"))
  }
}

final class OCIContractTests: XCTestCase {
  func makeBundle() throws -> (URL, OCIContract.Bundle) {
    let directory = FileManager.default.temporaryDirectory
      .appendingPathComponent(UUID().uuidString, isDirectory: true)
    let rootfs = directory.appendingPathComponent("rootfs", isDirectory: true)
    try FileManager.default.createDirectory(
      at: rootfs.appendingPathComponent("bin"), withIntermediateDirectories: true)
    FileManager.default.createFile(
      atPath: rootfs.appendingPathComponent("bin/tool").path, contents: Data())
    let config: [String: Any] = [
      "ociVersion": "1.0.2",
      "process": ["args": ["/bin/tool"], "cwd": "/work"],
      "root": ["path": "rootfs"],
      "annotations": ["org.paca.image": "base"],
    ]
    try JSONSerialization.data(withJSONObject: config)
      .write(to: directory.appendingPathComponent("config.json"))
    return (directory, try OCIContract.loadBundle(directory.path))
  }

  func testLoadBundleResolvesRootfsAndAnnotations() throws {
    let (directory, bundle) = try makeBundle()
    defer { try? FileManager.default.removeItem(at: directory) }
    XCTAssertEqual(bundle.rootfs.lastPathComponent, "rootfs")
    XCTAssertEqual(bundle.config.annotations?["org.paca.image"], "base")
    XCTAssertEqual(bundle.config.process?.cwd, "/work")
  }

  func testPathMapping() throws {
    let (directory, bundle) = try makeBundle()
    defer { try? FileManager.default.removeItem(at: directory) }
    let mount = "/Volumes/paca/rootfs"
    XCTAssertEqual(
      OCIContract.mapPath("/bin/tool", rootfsHost: bundle.rootfs.path, mountPoint: mount),
      mount + "/bin/tool")
    XCTAssertEqual(
      OCIContract.mapPath("/bin/sh", rootfsHost: bundle.rootfs.path, mountPoint: mount),
      "/bin/sh")
    XCTAssertEqual(
      OCIContract.mapCwd("/work", rootfsHost: bundle.rootfs.path, mountPoint: mount),
      mount + "/work")
    XCTAssertEqual(
      OCIContract.mapCwd("/", rootfsHost: bundle.rootfs.path, mountPoint: mount), mount)
    XCTAssertEqual(
      OCIContract.mapPath("sh", rootfsHost: bundle.rootfs.path, mountPoint: mount), "sh")
  }

  func testSignals() {
    XCTAssertEqual(OCIContract.signal("TERM"), SIGTERM)
    XCTAssertEqual(OCIContract.signal("SIGKILL"), SIGKILL)
    XCTAssertEqual(OCIContract.signal("9"), 9)
    XCTAssertNil(OCIContract.signal("NOPE"))
  }

  func testStateJSON() throws {
    var state = RunState(
      name: "c1", image: "base",
      imageDirectory: "/tmp/i", runDirectory: "/tmp/r",
      createdAt: "now", pid: getpid(), macAddress: "02:00:00:00:00:01", agentPort: 8080)
    state.bundle = "/tmp/bundle"
    state.mainStarted = false
    XCTAssertEqual(OCIContract.status(state), "created")
    state.mainStarted = true
    XCTAssertEqual(OCIContract.status(state), "running")
    state.mainExit = 3
    XCTAssertEqual(OCIContract.status(state), "stopped")
    let data = try OCIContract.stateJSON(state)
    let object = try JSONSerialization.jsonObject(with: data) as? [String: Any]
    XCTAssertEqual(object?["id"] as? String, "c1")
    XCTAssertEqual(object?["status"] as? String, "stopped")
    XCTAssertEqual(object?["pid"] as? Int, 0)
  }
}

final class FileLockTests: XCTestCase {
  func testSecondHolderIsRejectedUntilReleased() throws {
    let path = FileManager.default.temporaryDirectory
      .appendingPathComponent("paca-lock-\(UUID().uuidString)").path
    defer { try? FileManager.default.removeItem(atPath: path) }
    let first = try FileLock(path: path)
    XCTAssertThrowsError(try FileLock(path: path)) { error in
      guard case FileLockError.busy = error else {
        return XCTFail("unexpected error \(error)")
      }
    }
    first.close()
    let second = try FileLock(path: path)
    second.close()
  }
}

final class SharedFileLockTests: XCTestCase {
  func testSharedLocksCoexistAndExcludeWriters() throws {
    let path = FileManager.default.temporaryDirectory
      .appendingPathComponent("paca-lock-\(UUID().uuidString)").path
    defer { try? FileManager.default.removeItem(atPath: path) }
    let first = try FileLock(path: path, shared: true)
    let second = try FileLock(path: path, shared: true)
    XCTAssertThrowsError(try FileLock(path: path))
    first.close()
    XCTAssertThrowsError(try FileLock(path: path))
    second.close()
    let exclusive = try FileLock(path: path)
    exclusive.close()
  }
}

final class RunStateRootTests: XCTestCase {
  func testFindAndListUseSeparateRunsRoot() throws {
    let base = FileManager.default.temporaryDirectory
      .appendingPathComponent("paca-root-\(UUID().uuidString)", isDirectory: true)
    let home = base.appendingPathComponent("home", isDirectory: true)
    let root = base.appendingPathComponent("state", isDirectory: true)
    let directory = root.appendingPathComponent("runs/one", isDirectory: true)
    try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
    defer { try? FileManager.default.removeItem(at: base) }
    let state = RunState(
      name: "one", image: "base",
      imageDirectory: "/tmp/i", runDirectory: directory.path,
      createdAt: "now", pid: 0, macAddress: "02:00:00:00:00:01", agentPort: 8080)
    try state.save()

    XCTAssertEqual(
      try RunState.find(name: "one", home: home, root: root).runDirectory,
      directory.path)
    XCTAssertEqual(try RunState.list(home: home, root: root).count, 1)
    XCTAssertThrowsError(try RunState.find(name: "one", home: home))
  }
}
