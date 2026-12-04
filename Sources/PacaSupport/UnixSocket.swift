import Darwin
import Foundation

public enum UnixSocketError: Error, CustomStringConvertible {
  case socket(Int32)
  case bind(String, Int32)
  case listen(Int32)
  case accept(Int32)
  case connect(String, Int32)
  case pathTooLong(String)

  public var description: String {
    switch self {
    case .socket(let code): return "socket: \(String(cString: strerror(code)))"
    case .bind(let path, let code):
      return "bind \(path): \(String(cString: strerror(code)))"
    case .listen(let code): return "listen: \(String(cString: strerror(code)))"
    case .accept(let code): return "accept: \(String(cString: strerror(code)))"
    case .connect(let path, let code):
      return "connect \(path): \(String(cString: strerror(code)))"
    case .pathTooLong(let path): return "unix socket path too long: \(path)"
    }
  }
}

public enum UnixSocket {
  /// Fills a `sockaddr_un` for `path`. Callers must keep it under 104 bytes.
  static func address(path: String) throws -> sockaddr_un {
    var address = sockaddr_un()
    address.sun_family = sa_family_t(AF_UNIX)
    address.sun_len = UInt8(MemoryLayout<sockaddr_un>.size)
    let bytes = Array(path.utf8) + [0]
    guard bytes.count <= MemoryLayout.size(ofValue: address.sun_path) else {
      throw UnixSocketError.pathTooLong(path)
    }
    withUnsafeMutableBytes(of: &address.sun_path) { raw in
      raw.copyBytes(from: bytes)
    }
    return address
  }

  public static func connect(path: String, timeout: Double = 5) throws -> Int32 {
    let deadline = Date().addingTimeInterval(timeout)
    var lastCode: Int32 = 0
    while Date() < deadline {
      let descriptor = Darwin.socket(AF_UNIX, SOCK_STREAM, 0)
      guard descriptor >= 0 else { throw UnixSocketError.socket(errno) }
      var address = try address(path: path)
      let result = withUnsafePointer(to: &address) { pointer in
        pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) { socketAddress in
          Darwin.connect(descriptor, socketAddress, socklen_t(MemoryLayout<sockaddr_un>.size))
        }
      }
      if result == 0 { return descriptor }
      lastCode = errno
      Darwin.close(descriptor)
      if lastCode != ENOENT && lastCode != ECONNREFUSED && lastCode != EAGAIN {
        throw UnixSocketError.connect(path, lastCode)
      }
      Thread.sleep(forTimeInterval: 0.1)
    }
    throw UnixSocketError.connect(path, lastCode)
  }
}

public final class UnixListener {
  public let path: String
  private let fd: Int32

  public init(path: String) throws {
    self.path = path
    try? FileManager.default.removeItem(atPath: path)
    let descriptor = Darwin.socket(AF_UNIX, SOCK_STREAM, 0)
    guard descriptor >= 0 else { throw UnixSocketError.socket(errno) }
    self.fd = descriptor
    var address = try UnixSocket.address(path: path)
    let result = withUnsafePointer(to: &address) { pointer in
      pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) { socketAddress in
        Darwin.bind(descriptor, socketAddress, socklen_t(MemoryLayout<sockaddr_un>.size))
      }
    }
    guard result == 0 else {
      let code = errno
      Darwin.close(descriptor)
      throw UnixSocketError.bind(path, code)
    }
    guard Darwin.listen(descriptor, 16) == 0 else {
      let code = errno
      Darwin.close(descriptor)
      throw UnixSocketError.listen(code)
    }
  }

  public func accept() throws -> Int32 {
    let descriptor = Darwin.accept(fd, nil, nil)
    guard descriptor >= 0 else { throw UnixSocketError.accept(errno) }
    return descriptor
  }

  public func close() {
    Darwin.close(fd)
    try? FileManager.default.removeItem(atPath: path)
  }

  deinit {
    Darwin.close(fd)
  }
}
