import Darwin
import Foundation
import PacaProtocol

@main
struct PacaAgentMain {
  static func main() {
    signal(SIGPIPE, SIG_IGN)
    var port = pacaAgentDefaultPort
    var once = false
    var index = 1
    let arguments = CommandLine.arguments
    while index < arguments.count {
      switch arguments[index] {
      case "--port":
        if index + 1 < arguments.count, let parsed = UInt32(arguments[index + 1]) {
          port = parsed
          index += 1
        }
      case "--once":
        once = true
      default:
        break
      }
      index += 1
    }

    while true {
      do {
        let listener = try VsockListener(port: port)
        log("listening on vsock port \(port)")
        while true {
          let descriptor = try listener.accept()
          if once {
            serve(descriptor)
            return
          }
          DispatchQueue.global().async { serve(descriptor) }
        }
      } catch {
        log("\(error)")
        sleep(1)
      }
    }
  }

  static func serve(_ descriptor: Int32) {
    let socket = FrameSocket(fd: descriptor)
    do {
      try socket.writeJSON(.hello, HelloMessage(uid: getuid(), pid: getpid()))
      let frame = try socket.readFrame()
      switch frame.type {
      case .exec:
        let request = try JSONDecoder().decode(ExecRequest.self, from: frame.payload)
        try AgentExec.run(request, socket: socket)
      case .ping:
        try socket.writeFrame(Frame(type: .pong))
      default:
        throw AgentError("expected an exec or ping frame, got \(frame.type)")
      }
    } catch {
      try? socket.writeJSON(.error, ErrorMessage(message: "\(error)"))
    }
  }

  static func log(_ message: String) {
    FileHandle.standardError.write(Data("paca-agent: \(message)\n".utf8))
  }
}

struct AgentError: Error, CustomStringConvertible {
  let message: String
  init(_ message: String) { self.message = message }
  var description: String { message }
}

enum AgentExec {
  static func run(_ request: ExecRequest, socket: FrameSocket) throws {
    guard !request.command.isEmpty else {
      throw AgentError("empty command")
    }

    let process = Process()
    process.executableURL = URL(fileURLWithPath: "/usr/bin/env")
    process.arguments = request.command
    if let cwd = request.cwd {
      process.currentDirectoryURL = URL(fileURLWithPath: cwd)
    }
    if let environment = request.environment {
      process.environment = environment
    }

    let stdout = Pipe()
    let stderr = Pipe()
    process.standardOutput = stdout
    process.standardError = stderr
    process.standardInput = FileHandle.nullDevice

    try process.run()
    // The parent must drop its write ends or the readers never see EOF.
    try? stdout.fileHandleForWriting.close()
    try? stderr.fileHandleForWriting.close()

    let group = DispatchGroup()
    let broken = AtomicFlag()
    func pump(_ handle: FileHandle, type: FrameType) {
      group.enter()
      DispatchQueue.global().async {
        defer { group.leave() }
        while true {
          let data: Data
          do {
            data = try handle.read(upToCount: 64 * 1024) ?? Data()
          } catch {
            return
          }
          if data.isEmpty { return }
          do {
            try socket.writeFrame(Frame(type: type, payload: data))
          } catch {
            broken.set()
            // Stop the child so it does not outlive the connection.
            if process.isRunning { process.terminate() }
            return
          }
        }
      }
    }
    pump(stdout.fileHandleForReading, type: .stdout)
    pump(stderr.fileHandleForReading, type: .stderr)

    process.waitUntilExit()
    group.wait()
    if !broken.get() {
      try socket.writeJSON(.exit, ExitMessage(status: process.terminationStatus))
    }
  }
}

final class AtomicFlag {
  private var value = false
  private let lock = NSLock()

  func set() {
    lock.lock()
    value = true
    lock.unlock()
  }

  func get() -> Bool {
    lock.lock()
    defer { lock.unlock() }
    return value
  }
}
