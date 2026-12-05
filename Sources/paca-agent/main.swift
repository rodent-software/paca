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
    defer { socket.close() }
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

    var environment = ProcessInfo.processInfo.environment
    if let extra = request.environment {
      for (key, value) in extra { environment[key] = value }
    }
    var command = request.command
    if let requested = request.user?
      .trimmingCharacters(in: .whitespacesAndNewlines), !requested.isEmpty {
      let name = try resolveUser(requested)
      if name != "root" {
        guard access("/usr/bin/sudo", X_OK) == 0 else {
          throw AgentError("guest image has no /usr/bin/sudo for --user")
        }
        // -E keeps the request environment, -H derives HOME from the target
        // user, -n never prompts (the agent is root).
        command = ["/usr/bin/sudo", "-n", "-E", "-H", "-u", name] + command
      }
    }
    let child = try spawn(
      command: command, cwd: request.cwd, environment: environment,
      wantsStdin: request.stdin == true)
    try socket.writeJSON(.pid, PIDMessage(pid: child.pid))
    let stdinSink = StdinSink(child.stdin)
    let broken = AtomicFlag()
    let finished = AtomicFlag()
    let closed = AtomicFlag()

    let group = DispatchGroup()
    func pump(_ handle: FileHandle, type: FrameType) {
      group.enter()
      DispatchQueue.global().async {
        defer { group.leave() }
        // FileHandle.read(upToCount:) waits for EOF on a pipe, which turns
        // streaming into "everything at exit". Raw read(2) returns whatever is
        // available.
        let descriptor = handle.fileDescriptor
        var buffer = [UInt8](repeating: 0, count: 64 * 1024)
        // After the session ends, keep draining the pipe but stop forwarding:
        // a background service may hold it open and write later. Killing it
        // would defeat `cmd &`.
        var forwarding = true
        while true {
          let count = buffer.withUnsafeMutableBytes { raw in
            Darwin.read(descriptor, raw.baseAddress, raw.count)
          }
          if count < 0 {
            if errno == EINTR { continue }
            return
          }
          if count == 0 { return }
          if forwarding && !closed.get() {
            do {
              try socket.writeFrame(Frame(type: type, payload: Data(buffer[0..<count])))
            } catch {
              if finished.get() || closed.get() {
                forwarding = false
              } else {
                broken.set()
                killGroup(child.pid, SIGTERM)
                return
              }
            }
          }
        }
      }
    }
    pump(child.stdout, type: .stdout)
    pump(child.stderr, type: .stderr)

    // While the command runs, keep reading for signal frames and for the host
    // closing the connection. EOF means the host went away: stop the group.
    let reader = Thread {
      while true {
        let frame: Frame
        do {
          frame = try socket.readFrame()
        } catch {
          // A clean finish is followed by the host closing its end; that must
          // not kill background children. An early EOF means the client went
          // away, so stop the group.
          if finished.get() { return }
          broken.set()
          killGroup(child.pid, SIGTERM)
          return
        }
        switch frame.type {
        case .stdin:
          stdinSink.write(frame.payload)
        case .stdinEnd:
          stdinSink.close()
        case .signal:
          if let message = try? JSONDecoder().decode(SignalMessage.self, from: frame.payload) {
            let result = Darwin.kill(-child.pid, message.signal)
            let code = errno
            FileHandle.standardError.write(Data((
              "paca-agent: signal \(message.signal) to group \(child.pid): "
                + "result \(result) errno \(code)\n").utf8))
            if result != 0 { Darwin.kill(child.pid, message.signal) }
          }
        case .ping:
          try? socket.writeFrame(Frame(type: .pong))
        default:
          break
        }
      }
    }
    reader.start()

    let status = waitForExit(child.pid)
    finished.set()
    // Give the pumps a moment to flush buffered output, but never wait forever:
    // a grandchild can keep the pipes open after the command itself exits.
    let deadline = Date().addingTimeInterval(2)
    while group.wait(timeout: .now()) == .timedOut, Date() < deadline {
      Thread.sleep(forTimeInterval: 0.02)
    }
    if !broken.get() {
      try socket.writeJSON(.exit, ExitMessage(status: status))
    }
    closed.set()
    socket.close()
  }

  static func killGroup(_ pid: pid_t, _ signal: Int32) {
    // The child is a process-group leader, so negative pid reaches the whole
    // pipeline (sleep, xcodebuild, ...), not just the shell we spawned.
    if Darwin.kill(-pid, signal) != 0 {
      Darwin.kill(pid, signal)
    }
  }

  struct Child {
    var pid: pid_t
    var stdout: FileHandle
    var stderr: FileHandle
    var stdin: FileHandle?
  }

  /// Accepts a name or a numeric uid and returns a name sudo understands.
  static func resolveUser(_ text: String) throws -> String {
    var entry = passwd()
    var buffer = [CChar](repeating: 0, count: 1024)
    var result: UnsafeMutablePointer<passwd>?
    if let uid = UInt32(text) {
      let status = getpwuid_r(uid_t(uid), &entry, &buffer, buffer.count, &result)
      guard status == 0, let found = result, let name = found.pointee.pw_name else {
        throw AgentError("no guest user with uid \(uid)")
      }
      return String(cString: name)
    }
    let status = getpwnam_r(text, &entry, &buffer, buffer.count, &result)
    guard status == 0, result != nil else {
      throw AgentError("no guest user '\(text)'")
    }
    return text
  }

  static func spawn(
    command: [String], cwd: String?, environment: [String: String], wantsStdin: Bool
  ) throws -> Child {
    var inPipe: [Int32] = [0, 0]
    var outPipe: [Int32] = [0, 0]
    var errPipe: [Int32] = [0, 0]
    guard pipe(&inPipe) == 0 else { throw AgentError("pipe: \(String(cString: strerror(errno)))") }
    guard pipe(&outPipe) == 0 else { throw AgentError("pipe: \(String(cString: strerror(errno)))") }
    guard pipe(&errPipe) == 0 else {
      for descriptor in inPipe + outPipe { close(descriptor) }
      throw AgentError("pipe: \(String(cString: strerror(errno)))")
    }

    var actions: posix_spawn_file_actions_t?
    posix_spawn_file_actions_init(&actions)
    defer { posix_spawn_file_actions_destroy(&actions) }
    posix_spawn_file_actions_adddup2(&actions, inPipe[0], STDIN_FILENO)
    posix_spawn_file_actions_adddup2(&actions, outPipe[1], STDOUT_FILENO)
    posix_spawn_file_actions_adddup2(&actions, errPipe[1], STDERR_FILENO)
    for descriptor in [inPipe[0], inPipe[1], outPipe[0], outPipe[1], errPipe[0], errPipe[1]] {
      posix_spawn_file_actions_addclose(&actions, descriptor)
    }
    if let cwd {
      let result = posix_spawn_file_actions_addchdir_np(&actions, cwd)
      guard result == 0 else {
        for descriptor in inPipe + outPipe + errPipe { close(descriptor) }
        throw AgentError("chdir \(cwd): \(String(cString: strerror(result)))")
      }
    }

    var attributes: posix_spawnattr_t?
    posix_spawnattr_init(&attributes)
    defer { posix_spawnattr_destroy(&attributes) }
    var defaults = sigset_t()
    sigemptyset(&defaults)
    for signum in [SIGINT, SIGTERM, SIGHUP, SIGQUIT, SIGPIPE] {
      sigaddset(&defaults, signum)
    }
    posix_spawnattr_setsigdefault(&attributes, &defaults)
    var mask = sigset_t()
    sigemptyset(&mask)
    posix_spawnattr_setsigmask(&attributes, &mask)
    let flags = POSIX_SPAWN_SETPGROUP | POSIX_SPAWN_SETSIGDEF | POSIX_SPAWN_SETSIGMASK
    posix_spawnattr_setflags(&attributes, Int16(flags))
    posix_spawnattr_setpgroup(&attributes, 0)

    func duplicate(_ value: String) -> UnsafeMutablePointer<CChar>? {
      value.withCString { strdup($0) }
    }
    var arguments: [UnsafeMutablePointer<CChar>?] = [duplicate("env")]
    arguments.append(contentsOf: command.map { duplicate($0) })
    arguments.append(nil)
    var environmentPointers: [UnsafeMutablePointer<CChar>?] =
      environment.map { duplicate("\($0.key)=\($0.value)") }
    environmentPointers.append(nil)
    defer {
      for pointer in arguments where pointer != nil { free(pointer) }
      for pointer in environmentPointers where pointer != nil { free(pointer) }
    }

    var pid: pid_t = 0
    let result = arguments.withUnsafeBufferPointer { argv in
      environmentPointers.withUnsafeBufferPointer { envp in
        posix_spawn(
          &pid, "/usr/bin/env", &actions, &attributes,
          UnsafeMutablePointer(mutating: argv.baseAddress!),
          UnsafeMutablePointer(mutating: envp.baseAddress!))
      }
    }
    close(inPipe[0])
    close(outPipe[1])
    close(errPipe[1])
    guard result == 0 else {
      close(inPipe[1]); close(outPipe[0]); close(errPipe[0])
      throw AgentError("spawn: \(String(cString: strerror(result)))")
    }
    let stdinHandle = wantsStdin
      ? FileHandle(fileDescriptor: inPipe[1], closeOnDealloc: true) : nil
    if stdinHandle == nil { close(inPipe[1]) }
    return Child(
      pid: pid,
      stdout: FileHandle(fileDescriptor: outPipe[0], closeOnDealloc: true),
      stderr: FileHandle(fileDescriptor: errPipe[0], closeOnDealloc: true),
      stdin: stdinHandle)
  }

  static func waitForExit(_ pid: pid_t) -> Int32 {
    var status: Int32 = 0
    while waitpid(pid, &status, 0) == -1 {
      if errno == EINTR { continue }
      return 1
    }
    let terminatingSignal = status & 0x7F
    if terminatingSignal == 0 { return (status >> 8) & 0xFF }
    return 128 + terminatingSignal
  }
}

final class StdinSink {
  private var handle: FileHandle?
  private let lock = NSLock()

  init(_ handle: FileHandle?) {
    self.handle = handle
  }

  func write(_ data: Data) {
    lock.lock()
    defer { lock.unlock() }
    guard let handle else { return }
    let descriptor = handle.fileDescriptor
    data.withUnsafeBytes { raw in
      guard let base = raw.baseAddress else { return }
      var total = 0
      while total < raw.count {
        let written = Darwin.write(descriptor, base + total, raw.count - total)
        if written < 0 {
          if errno == EINTR { continue }
          self.handle = nil
          return
        }
        total += written
      }
    }
  }

  func close() {
    lock.lock()
    defer { lock.unlock() }
    try? handle?.close()
    handle = nil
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
