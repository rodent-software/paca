import Darwin
import Foundation

public let pacaAgentProtocolVersion = 1
public let pacaAgentDefaultPort: UInt32 = 8080

public struct HelloMessage: Codable {
  public var protocolVersion: Int
  public var service: String
  public var uid: UInt32
  public var pid: Int32

  public init(protocolVersion: Int = pacaAgentProtocolVersion, service: String = "paca-agent",
              uid: UInt32, pid: Int32) {
    self.protocolVersion = protocolVersion
    self.service = service
    self.uid = uid
    self.pid = pid
  }
}

public struct ExecRequest: Codable {
  public var command: [String]
  public var cwd: String?
  public var environment: [String: String]?
  /// When true the agent keeps the child's stdin open and feeds it from
  /// `.stdin` frames until `.stdinEnd`.
  public var stdin: Bool?
  /// Guest user to run the process as (name, or a numeric uid the agent
  /// resolves). Nil means the agent's own user (root).
  public var user: String?

  public init(
    command: [String], cwd: String? = nil, environment: [String: String]? = nil,
    stdin: Bool? = nil, user: String? = nil
  ) {
    self.command = command
    self.cwd = cwd
    self.environment = environment
    self.stdin = stdin
    self.user = user
  }
}

public struct SignalMessage: Codable {
  public var signal: Int32
  public init(signal: Int32) { self.signal = signal }
}

public struct StatusMessage: Codable {
  public var name: String
  public var image: String
  public var pid: Int32
  public var agentPort: UInt32
  public var running: Bool
  public var ready: Bool
  public var guestIP: String?
  public init(name: String, image: String, pid: Int32, agentPort: UInt32,
              running: Bool, ready: Bool, guestIP: String? = nil) {
    self.name = name
    self.image = image
    self.pid = pid
    self.agentPort = agentPort
    self.running = running
    self.ready = ready
    self.guestIP = guestIP
  }
}

/// The guest pid of a freshly spawned process, sent before any output.
public struct PIDMessage: Codable {
  public var pid: Int32
  public init(pid: Int32) { self.pid = pid }
}

/// A request to run a container's main process detached from the control
/// connection, with its output written to host files.
public struct StartMessage: Codable {
  public var command: [String]
  public var cwd: String?
  public var environment: [String: String]?
  public var stdout: String
  public var stderr: String
  public var user: String?
  public init(command: [String], cwd: String? = nil,
              environment: [String: String]? = nil,
              stdout: String, stderr: String, user: String? = nil) {
    self.command = command
    self.cwd = cwd
    self.environment = environment
    self.stdout = stdout
    self.stderr = stderr
    self.user = user
  }
}

public struct StartedMessage: Codable {
  public var pid: Int32?
  public init(pid: Int32?) { self.pid = pid }
}

public struct NetworkMessage: Codable {
  public var address: String?
  /// Publish mappings that could not be started (for example a busy host port).
  public var errors: [String]?
  public init(address: String?, errors: [String]? = nil) {
    self.address = address
    self.errors = errors
  }
}

public struct ExitMessage: Codable {
  public var status: Int32
  public init(status: Int32) { self.status = status }
}

public struct ErrorMessage: Codable {
  public var message: String
  public init(message: String) { self.message = message }
}

public enum VsockError: Error, CustomStringConvertible {
  case socket(Int32)
  case bind(Int32)
  case listen(Int32)
  case accept(Int32)

  public var description: String {
    switch self {
    case .socket(let code): return "vsock socket failed: \(String(cString: strerror(code)))"
    case .bind(let code): return "vsock bind failed: \(String(cString: strerror(code)))"
    case .listen(let code): return "vsock listen failed: \(String(cString: strerror(code)))"
    case .accept(let code): return "vsock accept failed: \(String(cString: strerror(code)))"
    }
  }
}

/// Guest-side AF_VSOCK listener. The host connects to this port through
/// VZVirtioSocketDevice; the host itself cannot use AF_VSOCK.
public final class VsockListener {
  public let port: UInt32
  private let fd: Int32

  public init(port: UInt32 = pacaAgentDefaultPort) throws {
    self.port = port
    let descriptor = Darwin.socket(AF_VSOCK, SOCK_STREAM, 0)
    guard descriptor >= 0 else { throw VsockError.socket(errno) }
    self.fd = descriptor

    var reuse: Int32 = 1
    setsockopt(descriptor, SOL_SOCKET, SO_REUSEADDR, &reuse,
               socklen_t(MemoryLayout<Int32>.size))

    var address = sockaddr_vm()
    address.svm_len = UInt8(MemoryLayout<sockaddr_vm>.size)
    address.svm_family = sa_family_t(AF_VSOCK)
    address.svm_cid = UInt32.max  // VMADDR_CID_ANY
    address.svm_port = port

    let result = withUnsafePointer(to: &address) { pointer in
      pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) { socketAddress in
        Darwin.bind(descriptor, socketAddress, socklen_t(MemoryLayout<sockaddr_vm>.size))
      }
    }
    guard result == 0 else {
      let code = errno
      Darwin.close(descriptor)
      throw VsockError.bind(code)
    }
    guard Darwin.listen(descriptor, SOMAXCONN) == 0 else {
      let code = errno
      Darwin.close(descriptor)
      throw VsockError.listen(code)
    }
  }

  public func accept() throws -> Int32 {
    var address = sockaddr_vm()
    var length = socklen_t(MemoryLayout<sockaddr_vm>.size)
    let client = withUnsafeMutablePointer(to: &address) { pointer in
      pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) { socketAddress in
        Darwin.accept(fd, socketAddress, &length)
      }
    }
    guard client >= 0 else { throw VsockError.accept(errno) }
    return client
  }

  public func close() {
    Darwin.close(fd)
  }

  deinit {
    Darwin.close(fd)
  }
}
