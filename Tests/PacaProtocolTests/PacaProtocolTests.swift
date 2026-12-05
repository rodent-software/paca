import Darwin
import Foundation
import XCTest

@testable import PacaProtocol

final class FrameSocketTests: XCTestCase {
  var pair: [FrameSocket] = []

  override func setUpWithError() throws {
    var descriptors: [Int32] = [0, 0]
    XCTAssertEqual(socketpair(AF_UNIX, SOCK_STREAM, 0, &descriptors), 0)
    pair = [FrameSocket(fd: descriptors[0]), FrameSocket(fd: descriptors[1])]
  }

  override func tearDown() {
    pair.forEach { $0.close() }
    pair = []
  }

  func testJSONRoundTrip() throws {
    let hello = HelloMessage(uid: 501, pid: 42)
    try pair[0].writeJSON(.hello, hello)

    let (type, decoded) = try pair[1].readPayload(HelloMessage.self)
    XCTAssertEqual(type, .hello)
    XCTAssertEqual(decoded.protocolVersion, pacaAgentProtocolVersion)
    XCTAssertEqual(decoded.uid, 501)
    XCTAssertEqual(decoded.pid, 42)
    XCTAssertEqual(decoded.service, "paca-agent")
  }

  func testExecRequestRoundTrip() throws {
    let request = ExecRequest(
      command: ["sh", "-c", "echo hi"], cwd: "/tmp", environment: ["A": "b"])
    try pair[0].writeJSON(.exec, request)

    let (type, decoded) = try pair[1].readPayload(ExecRequest.self)
    XCTAssertEqual(type, .exec)
    XCTAssertEqual(decoded.command, ["sh", "-c", "echo hi"])
    XCTAssertEqual(decoded.cwd, "/tmp")
    XCTAssertEqual(decoded.environment, ["A": "b"])
  }

  func testStreamsPreserveOrderAndBytes() throws {
    let payloads = [
      Data("first".utf8),
      Data(repeating: 0xAB, count: 100_000),
      Data("last".utf8),
    ]
    let written = expectation(description: "writer finished")
    DispatchQueue.global().async {
      defer { written.fulfill() }
      for payload in payloads {
        try? self.pair[0].writeFrame(Frame(type: .stdout, payload: payload))
      }
    }
    for expected in payloads {
      let frame = try pair[1].readFrame()
      XCTAssertEqual(frame.type, .stdout)
      XCTAssertEqual(frame.payload, expected)
    }
    wait(for: [written], timeout: 10)
  }

  func testLargeFrame() throws {
    let payload = Data((0..<(1 << 20)).map { UInt8($0 % 251) })
    let written = expectation(description: "writer finished")
    DispatchQueue.global().async {
      defer { written.fulfill() }
      try? self.pair[0].writeFrame(Frame(type: .stdout, payload: payload))
    }
    let frame = try pair[1].readFrame()
    XCTAssertEqual(frame.payload, payload)
    wait(for: [written], timeout: 10)
  }

  func testPeerCloseThrowsClosed() throws {
    pair[0].close()
    XCTAssertThrowsError(try pair[1].readFrame()) { error in
      guard case FrameCodecError.closed = error else {
        return XCTFail("expected closed, got \(error)")
      }
    }
  }

  func testUnknownFrameTypeIsRejected() throws {
    var bytes = Data()
    var length = UInt32(2).bigEndian
    withUnsafeBytes(of: &length) { bytes.append(contentsOf: $0) }
    bytes.append(99)
    bytes.append(0x00)
    try bytes.withUnsafeBytes { buffer in
      _ = Darwin.write(pair[0].fd, buffer.baseAddress, buffer.count)
    }
    XCTAssertThrowsError(try pair[1].readFrame()) { error in
      guard case FrameCodecError.unknownFrameType(99) = error else {
        return XCTFail("expected unknownFrameType, got \(error)")
      }
    }
  }

  func testOversizedFrameIsRejected() throws {
    let receiver = FrameSocket(fd: pair[1].fd, closeOnDeinit: false, maximumFrameBytes: 8)
    var bytes = Data()
    var length = UInt32(1000).bigEndian
    withUnsafeBytes(of: &length) { bytes.append(contentsOf: $0) }
    bytes.append(FrameType.stdout.rawValue)
    try bytes.withUnsafeBytes { buffer in
      _ = Darwin.write(pair[0].fd, buffer.baseAddress, buffer.count)
    }
    XCTAssertThrowsError(try receiver.readFrame())
  }
}

final class ProtocolMessageTests: XCTestCase {
  func testErrorMessageRoundTrip() throws {
    let message = ErrorMessage(message: "boom")
    let data = try JSONEncoder().encode(message)
    XCTAssertEqual(try JSONDecoder().decode(ErrorMessage.self, from: data).message, "boom")
  }

  func testDefaultPort() {
    XCTAssertEqual(pacaAgentDefaultPort, 8080)
    XCTAssertEqual(pacaAgentProtocolVersion, 1)
  }
}

final class ControlMessageTests: XCTestCase {
  func testSignalMessageRoundTrip() throws {
    let data = try JSONEncoder().encode(SignalMessage(signal: 15))
    XCTAssertEqual(try JSONDecoder().decode(SignalMessage.self, from: data).signal, 15)
  }

  func testStatusMessageRoundTrip() throws {
    let status = StatusMessage(
      name: "run", image: "macos", pid: 42, agentPort: 8080, running: true, ready: true)
    let data = try JSONEncoder().encode(status)
    let decoded = try JSONDecoder().decode(StatusMessage.self, from: data)
    XCTAssertEqual(decoded.name, "run")
    XCTAssertEqual(decoded.pid, 42)
    XCTAssertTrue(decoded.running)
  }

  func testControlFrameTypesAreStable() {
    XCTAssertEqual(FrameType.stop.rawValue, 9)
    XCTAssertEqual(FrameType.status.rawValue, 10)
    XCTAssertEqual(FrameType.signal.rawValue, 11)
  }
}

final class StdinMessageTests: XCTestCase {
  func testExecRequestCarriesStdinFlag() throws {
    let request = ExecRequest(command: ["cat"], stdin: true)
    let data = try JSONEncoder().encode(request)
    let decoded = try JSONDecoder().decode(ExecRequest.self, from: data)
    XCTAssertEqual(decoded.stdin, true)
  }

  func testStdinFrameTypesAreStable() {
    XCTAssertEqual(FrameType.stdin.rawValue, 12)
    XCTAssertEqual(FrameType.stdinEnd.rawValue, 13)
  }
}

final class NetworkMessageTests: XCTestCase {
  func testNetworkFrameTypeIsStable() {
    XCTAssertEqual(FrameType.network.rawValue, 14)
  }

  func testNetworkMessageRoundTrips() throws {
    let data = try JSONEncoder().encode(NetworkMessage(address: "192.168.64.219"))
    let decoded = try JSONDecoder().decode(NetworkMessage.self, from: data)
    XCTAssertEqual(decoded.address, "192.168.64.219")
  }
}

final class StartFrameTests: XCTestCase {
  func testLifecycleFrameTypesAreStable() {
    XCTAssertEqual(FrameType.pid.rawValue, 15)
    XCTAssertEqual(FrameType.started.rawValue, 16)
    XCTAssertEqual(FrameType.start.rawValue, 17)
  }
}

final class UserMessageTests: XCTestCase {
  func testExecRequestCarriesUser() throws {
    let data = try JSONEncoder().encode(ExecRequest(command: ["id"], user: "admin"))
    XCTAssertEqual(try JSONDecoder().decode(ExecRequest.self, from: data).user, "admin")
  }

  func testStartMessageCarriesUser() throws {
    let message = StartMessage(
      command: ["id"], stdout: "/tmp/o", stderr: "/tmp/e", user: "501")
    let data = try JSONEncoder().encode(message)
    XCTAssertEqual(try JSONDecoder().decode(StartMessage.self, from: data).user, "501")
  }
}
