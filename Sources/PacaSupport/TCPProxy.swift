import Darwin
import Foundation

/// A minimal blocking TCP forwarder: a loopback listener that connects to a
/// per-connection target. Targets are resolved on each accept, so a guest whose
/// address was configured after the listener started is still reachable.
public final class TCPProxy {
  public let listenPort: UInt16
  private let targetResolver: () -> (host: String, port: UInt16)?
  private let listener: Int32

  public convenience init(
    listenPort: UInt16, targetHost: String, targetPort: UInt16
  ) throws {
    try self.init(listenPort: listenPort, targetPort: targetPort) {
      (targetHost, targetPort)
    }
  }

  public init(
    listenPort: UInt16, targetPort: UInt16,
    targetResolver: @escaping () -> (host: String, port: UInt16)?
  ) throws {
    self.listenPort = listenPort
    self.targetResolver = targetResolver

    let fd = socket(AF_INET, SOCK_STREAM, 0)
    guard fd >= 0 else { throw POSIXError(.ENFILE) }
    var reuse: Int32 = 1
    setsockopt(fd, SOL_SOCKET, SO_REUSEADDR, &reuse, socklen_t(MemoryLayout<Int32>.size))
    var address = sockaddr_in()
    address.sin_len = UInt8(MemoryLayout<sockaddr_in>.size)
    address.sin_family = sa_family_t(AF_INET)
    address.sin_port = listenPort.bigEndian
    address.sin_addr.s_addr = inet_addr("127.0.0.1")
    let bound = withUnsafePointer(to: &address) { pointer in
      pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) {
        bind(fd, $0, socklen_t(MemoryLayout<sockaddr_in>.size))
      }
    }
    guard bound == 0, listen(fd, 16) == 0 else {
      let code = errno
      close(fd)
      throw POSIXError(POSIXErrorCode(rawValue: code) ?? .EIO)
    }
    self.listener = fd
  }

  deinit { close(listener) }

  public func start() {
    DispatchQueue.global().async { [self] in
      while true {
        let client = accept(listener, nil, nil)
        guard client >= 0 else { continue }
        DispatchQueue.global().async { [self] in
          bridge(client)
        }
      }
    }
  }

  private func bridge(_ client: Int32) {
    guard let target = targetResolver(),
          let upstream = connectToTarget(host: target.host, port: target.port) else {
      close(client)
      return
    }
    DispatchQueue.global().async {
      self.pump(from: client, to: upstream)
      shutdown(upstream, SHUT_WR)
    }
    pump(from: upstream, to: client)
    shutdown(client, SHUT_WR)
    close(client)
    close(upstream)
  }

  private func connectToTarget(host: String, port: UInt16) -> Int32? {
    var hints = addrinfo()
    hints.ai_family = AF_INET
    hints.ai_socktype = SOCK_STREAM
    var result: UnsafeMutablePointer<addrinfo>?
    guard getaddrinfo(host, String(port), &hints, &result) == 0,
          let info = result else { return nil }
    defer { freeaddrinfo(result) }
    let fd = socket(info.pointee.ai_family, info.pointee.ai_socktype, info.pointee.ai_protocol)
    guard fd >= 0 else { return nil }
    guard connect(fd, info.pointee.ai_addr, info.pointee.ai_addrlen) == 0 else {
      close(fd)
      return nil
    }
    return fd
  }

  private func pump(from source: Int32, to destination: Int32) {
    var buffer = [UInt8](repeating: 0, count: 64 * 1024)
    while true {
      let count = buffer.withUnsafeMutableBytes { read(source, $0.baseAddress, $0.count) }
      if count > 0 {
        var written = 0
        while written < count {
          let sent = buffer.withUnsafeBytes {
            write(destination, $0.baseAddress!.advanced(by: written), count - written)
          }
          if sent <= 0 { return }
          written += sent
        }
      } else if count == 0 {
        return
      } else if errno != EINTR {
        return
      }
    }
  }
}
