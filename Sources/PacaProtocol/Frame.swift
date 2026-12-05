import Darwin
import Foundation

public enum FrameType: UInt8 {
  case hello = 1
  case exec = 2
  case stdout = 3
  case stderr = 4
  case exit = 5
  case error = 6
  case ping = 7
  case pong = 8
  case stop = 9
  case status = 10
  case signal = 11
  case stdin = 12
  case stdinEnd = 13
  case network = 14
  case pid = 15
  case started = 16
  case start = 17
}

public struct Frame {
  public var type: FrameType
  public var payload: Data

  public init(type: FrameType, payload: Data = Data()) {
    self.type = type
    self.payload = payload
  }
}

public enum FrameCodecError: Error, CustomStringConvertible {
  case closed
  case readFailed(Int32)
  case writeFailed(Int32)
  case oversizedFrame(Int)
  case unknownFrameType(UInt8)

  public var description: String {
    switch self {
    case .closed: return "peer closed the connection"
    case .readFailed(let code): return "read failed: \(String(cString: strerror(code)))"
    case .writeFailed(let code): return "write failed: \(String(cString: strerror(code)))"
    case .oversizedFrame(let size): return "frame too large: \(size) bytes"
    case .unknownFrameType(let type): return "unknown frame type \(type)"
    }
  }
}

/// Length-prefixed frames over a socket file descriptor:
///
///     [4-byte big-endian length][1-byte type][payload]
///
/// Reads are single-threaded; writes are serialized so stdout/stderr readers can
/// share a connection.
public final class FrameSocket: @unchecked Sendable {
  public let fd: Int32
  public let maximumFrameBytes: Int
  private let closeOnDeinit: Bool
  private let writeLock = NSLock()
  private let closeLock = NSLock()
  private var isClosed = false

  public init(fd: Int32, closeOnDeinit: Bool = true, maximumFrameBytes: Int = 16 << 20) {
    self.fd = fd
    self.closeOnDeinit = closeOnDeinit
    self.maximumFrameBytes = maximumFrameBytes
  }

  deinit {
    if closeOnDeinit { Darwin.close(fd) }
  }

  public func close() {
    closeLock.lock()
    guard !isClosed else {
      closeLock.unlock()
      return
    }
    isClosed = true
    closeLock.unlock()
    Darwin.shutdown(fd, SHUT_RDWR)
    Darwin.close(fd)
  }

  public func readFrame() throws -> Frame {
    let header = try readExactly(4)
    let length = Int(header.withUnsafeBytes { $0.loadUnaligned(as: UInt32.self).bigEndian })
    guard length >= 1 else { throw FrameCodecError.unknownFrameType(0) }
    guard length <= maximumFrameBytes else { throw FrameCodecError.oversizedFrame(length) }
    let body = try readExactly(length)
    guard let type = FrameType(rawValue: body[body.startIndex]) else {
      throw FrameCodecError.unknownFrameType(body[body.startIndex])
    }
    return Frame(type: type, payload: body.dropFirst())
  }

  public func writeFrame(_ frame: Frame) throws {
    var data = Data(capacity: 5 + frame.payload.count)
    var length = UInt32(frame.payload.count + 1).bigEndian
    withUnsafeBytes(of: &length) { data.append(contentsOf: $0) }
    data.append(frame.type.rawValue)
    data.append(frame.payload)

    writeLock.lock()
    defer { writeLock.unlock() }
    try writeAll(data)
  }

  public func writeJSON<T: Encodable>(_ type: FrameType, _ value: T) throws {
    let encoder = JSONEncoder()
    encoder.outputFormatting = [.sortedKeys]
    try writeFrame(Frame(type: type, payload: try encoder.encode(value)))
  }

  public func readPayload<T: Decodable>(_ type: T.Type) throws -> (FrameType, T) {
    let frame = try readFrame()
    return (frame.type, try JSONDecoder().decode(T.self, from: frame.payload))
  }

  private func readExactly(_ count: Int) throws -> Data {
    var data = Data(count: count)
    var total = 0
    try data.withUnsafeMutableBytes { (buffer: UnsafeMutableRawBufferPointer) in
      guard let base = buffer.baseAddress else { return }
      while total < count {
        let read = Darwin.read(fd, base + total, count - total)
        if read < 0 {
          if errno == EINTR { continue }
          throw FrameCodecError.readFailed(errno)
        }
        if read == 0 { throw FrameCodecError.closed }
        total += read
      }
    }
    return data
  }

  private func writeAll(_ data: Data) throws {
    try data.withUnsafeBytes { (buffer: UnsafeRawBufferPointer) in
      guard let base = buffer.baseAddress else { return }
      var total = 0
      while total < buffer.count {
        let written = Darwin.write(fd, base + total, buffer.count - total)
        if written < 0 {
          if errno == EINTR { continue }
          throw FrameCodecError.writeFailed(errno)
        }
        if written == 0 { throw FrameCodecError.writeFailed(EPIPE) }
        total += written
      }
    }
  }
}
