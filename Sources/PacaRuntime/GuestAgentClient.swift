import Darwin
import Foundation
import PacaProtocol
@preconcurrency import Virtualization

/// Host side of the guest agent protocol: one connection can run one command,
/// streaming stdout/stderr frames until the exit frame.
public final class GuestAgentClient {
  public let hello: HelloMessage
  public let connection: VZVirtioSocketConnection
  private let socket: FrameSocket

  private init(connection: VZVirtioSocketConnection, socket: FrameSocket, hello: HelloMessage) {
    self.connection = connection
    self.socket = socket
    self.hello = hello
  }

  /// Takes the VZ connection, duplicates the descriptor so both owners can
  /// close independently, and reads the agent's hello frame.
  public static func connect(
    connection: VZVirtioSocketConnection, timeout: Double = 10
  ) async throws -> GuestAgentClient {
    let boxed = UncheckedConnection(value: connection)
    return try await withCheckedThrowingContinuation {
      (continuation: CheckedContinuation<GuestAgentClient, Error>) in
      DispatchQueue.global().async {
        let descriptor = fcntl(boxed.value.fileDescriptor, F_DUPFD_CLOEXEC, 0)
        // VZ and the frame socket must not race to close the same descriptor;
        // the duplicated fd is ours, so release VZ's immediately.
        boxed.value.close()
        guard descriptor >= 0 else {
          continuation.resume(throwing: RuntimeError.network(
            "could not duplicate the vsock descriptor: \(String(cString: strerror(errno)))"))
          return
        }
        let socket = FrameSocket(fd: descriptor)
        let watchdog = Watchdog(seconds: timeout) { socket.close() }
        defer { watchdog.cancel() }
        do {
          let frame = try socket.readFrame()
          guard frame.type == .hello else {
            throw RuntimeError.network("agent sent \(frame.type) before hello")
          }
          let hello = try JSONDecoder().decode(HelloMessage.self, from: frame.payload)
          guard hello.protocolVersion == pacaAgentProtocolVersion else {
            throw RuntimeError.network(
              "agent speaks protocol \(hello.protocolVersion), host speaks "
                + "\(pacaAgentProtocolVersion)")
          }
          continuation.resume(
            returning: GuestAgentClient(connection: boxed.value, socket: socket, hello: hello))
        } catch {
          socket.close()
          continuation.resume(
            throwing: watchdog.fired
              ? RuntimeError.network("agent handshake timed out after \(Int(timeout))s")
              : error)
        }
      }
    }
  }

  public func exec(
    command: [String],
    cwd: String? = nil,
    environment: [String: String]? = nil,
    timeout: Double = 600,
    stdin: FileHandle? = nil,
    stdinOpen: Bool = false,
    user: String? = nil,
    onPID: ((Int32) -> Void)? = nil,
    onExecSent: (() -> Void)? = nil,
    onStdout: @escaping (Data) -> Void,
    onStderr: @escaping (Data) -> Void
  ) async throws -> Int32 {
    guard !command.isEmpty else { throw RuntimeError.ssh("empty command") }
    let socket = self.socket
    return try await withCheckedThrowingContinuation {
      (continuation: CheckedContinuation<Int32, Error>) in
      DispatchQueue.global().async {
        let watchdog = Watchdog(seconds: timeout) { socket.close() }
        defer { watchdog.cancel() }
        do {
          try socket.writeJSON(
            .exec,
            ExecRequest(
              command: command, cwd: cwd, environment: environment,
              stdin: (stdin != nil || stdinOpen) ? true : nil, user: user))
          // The exec frame is on the wire now. A caller that forwards stdin from
          // another reader must start it only here, not before: the agent reads
          // one frame (exec or ping) before entering its stdin loop, and a stdin
          // frame that arrives first is rejected as a protocol error.
          onExecSent?()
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
                  try socket.writeFrame(Frame(type: .stdin, payload: Data(buffer[0..<count])))
                } catch {
                  return
                }
              }
              try? socket.writeFrame(Frame(type: .stdinEnd))
            }.start()
          }
          while true {
            let frame = try socket.readFrame()
            switch frame.type {
            case .stdout:
              onStdout(frame.payload)
            case .stderr:
              onStderr(frame.payload)
            case .pid:
              let pid = try JSONDecoder().decode(PIDMessage.self, from: frame.payload)
              onPID?(pid.pid)
            case .exit:
              let exit = try JSONDecoder().decode(ExitMessage.self, from: frame.payload)
              continuation.resume(returning: exit.status)
              return
            case .error:
              let error = try JSONDecoder().decode(ErrorMessage.self, from: frame.payload)
              throw RuntimeError.ssh(error.message)
            default:
              throw RuntimeError.ssh("unexpected agent frame \(frame.type)")
            }
          }
        } catch {
          if watchdog.fired {
            continuation.resume(
              throwing: RuntimeError.ssh("command timed out after \(Int(timeout))s"))
          } else {
            continuation.resume(throwing: error)
          }
        }
      }
    }
  }

  public func sendStdin(_ data: Data) throws {
    try socket.writeFrame(Frame(type: .stdin, payload: data))
  }

  public func closeStdin() throws {
    try socket.writeFrame(Frame(type: .stdinEnd))
  }

  /// Forwards a signal to the running child (the agent maps it to kill(2)).
  public func sendSignal(_ signal: Int32) throws {
    try socket.writeJSON(.signal, SignalMessage(signal: signal))
  }

  public func close() {
    socket.close()
  }
}

/// Runs `action` once after `seconds` unless cancelled first.
private struct UncheckedConnection: @unchecked Sendable {
  let value: VZVirtioSocketConnection
}

final class Watchdog {
  private let source: DispatchSourceTimer
  private let lock = NSLock()
  private var firedValue = false

  var fired: Bool {
    lock.lock()
    defer { lock.unlock() }
    return firedValue
  }

  init(seconds: Double, queue: DispatchQueue = .global(), action: @escaping () -> Void) {
    source = DispatchSource.makeTimerSource(queue: queue)
    source.schedule(deadline: .now() + max(seconds, 0.1))
    source.setEventHandler { [weak self] in
      guard let self else { return }
      self.lock.lock()
      self.firedValue = true
      self.lock.unlock()
      action()
    }
    source.resume()
  }

  func cancel() {
    source.cancel()
  }
}
