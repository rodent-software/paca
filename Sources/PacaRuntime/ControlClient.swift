import Foundation
import PacaProtocol
import PacaSupport

/// Blocking client for the VM host daemon's control socket. Used by
/// `paca exec|stop|status`; the daemon owns the VM and the vsock connection.
public final class ControlClient {
  private let socket: FrameSocket

  private init(fd: Int32) {
    self.socket = FrameSocket(fd: fd)
  }

  public static func connect(runDirectory: URL, timeout: Double = 10) throws -> ControlClient {
    let path = runDirectory.appendingPathComponent(RunState.controlName).path
    let fd = try UnixSocket.connect(path: path, timeout: timeout)
    return ControlClient(fd: fd)
  }

  public func status() throws -> StatusMessage {
    try socket.writeFrame(Frame(type: .status))
    let frame = try socket.readFrame()
    guard frame.type == .status else {
      throw RuntimeError.vm("control server answered \(frame.type) to status")
    }
    return try JSONDecoder().decode(StatusMessage.self, from: frame.payload)
  }

  /// Asks the VM host to assign the guest's manual network configuration and
  /// returns the address it settled on, or nil if configuration failed.
  public func network() throws -> NetworkMessage {
    try socket.writeFrame(Frame(type: .network))
    let frame = try socket.readFrame()
    guard frame.type == .network else {
      throw RuntimeError.vm("control server answered \(frame.type) to network")
    }
    return try JSONDecoder().decode(NetworkMessage.self, from: frame.payload)
  }

  /// Launches a container's main process in the VM host; output is written to
  /// the given host files. Returns once the guest pid is known (or null).
  public func start(_ request: StartMessage) throws -> StartedMessage {
    try socket.writeJSON(.start, request)
    let frame = try socket.readFrame()
    if frame.type == .error {
      let error = try JSONDecoder().decode(ErrorMessage.self, from: frame.payload)
      throw RuntimeError.ssh(error.message)
    }
    guard frame.type == .started else {
      throw RuntimeError.vm("control server answered \(frame.type) to start")
    }
    return try JSONDecoder().decode(StartedMessage.self, from: frame.payload)
  }

  public func stop() throws {
    try socket.writeFrame(Frame(type: .stop))
    while true {
      let frame: Frame
      do {
        frame = try socket.readFrame()
      } catch {
        // The daemon may exit before the final frame reaches us.
        return
      }
      switch frame.type {
      case .exit:
        return
      case .error:
        let message = try JSONDecoder().decode(ErrorMessage.self, from: frame.payload)
        throw RuntimeError.vm(message.message)
      default:
        continue
      }
    }
  }

  public func sendSignal(_ signal: Int32) throws {
    try socket.writeJSON(.signal, SignalMessage(signal: signal))
  }

  public func exec(
    command: [String],
    cwd: String? = nil,
    environment: [String: String]? = nil,
    timeout: Double = 600,
    stdin: FileHandle? = nil,
    user: String? = nil,
    onStdout: (Data) -> Void,
    onStderr: (Data) -> Void
  ) throws -> Int32 {
    guard !command.isEmpty else { throw RuntimeError.ssh("empty command") }
    let watchdog = Watchdog(seconds: timeout) { self.socket.close() }
    defer { watchdog.cancel() }

    try socket.writeJSON(
      .exec,
      ExecRequest(
        command: command, cwd: cwd, environment: environment,
        stdin: stdin != nil ? true : nil, user: user))
    if let stdin {
      let descriptor = stdin.fileDescriptor
      Thread {
        var buffer = [UInt8](repeating: 0, count: 64 * 1024)
        while true {
          let count = buffer.withUnsafeMutableBytes { raw in
            Darwin.read(descriptor, raw.baseAddress, raw.count)
          }
          if count < 0 {
            if errno == EINTR { continue }
            return
          }
          if count == 0 { break }
          do {
            try self.socket.writeFrame(Frame(type: .stdin, payload: Data(buffer[0..<count])))
          } catch {
            return
          }
        }
        try? self.socket.writeFrame(Frame(type: .stdinEnd))
      }.start()
    }
    while true {
      do {
        let frame = try socket.readFrame()
        switch frame.type {
        case .stdout:
          onStdout(frame.payload)
        case .stderr:
          onStderr(frame.payload)
        case .exit:
          return try JSONDecoder().decode(ExitMessage.self, from: frame.payload).status
        case .error:
          let message = try JSONDecoder().decode(ErrorMessage.self, from: frame.payload)
          throw RuntimeError.ssh(message.message)
        default:
          continue
        }
      } catch {
        if watchdog.fired {
          throw RuntimeError.ssh("command timed out after \(Int(timeout))s")
        }
        throw error
      }
    }
  }

  public func close() {
    socket.close()
  }
}
