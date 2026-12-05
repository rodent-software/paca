import Foundation
import PacaProtocol
import PacaSupport

/// The long-lived process that owns a created run's VM. It boots the guest,
/// then serves `exec`/`stop`/`status` requests on a Unix socket, forwarding exec
/// to the guest agent over vsock.
public enum VMHost {
  @MainActor
  public static func serve(runDirectory: URL, bootTimeout: Double = 180) async throws {
    let state = try RunState.load(from: runDirectory)
    if state.transport == "ssh" {
      try await serveSSH(runDirectory: runDirectory, bootTimeout: bootTimeout)
      return
    }
    let listener: UnixListener

    let vm = try VirtualMachine(
      directory: runDirectory, macAddress: state.macAddress,
      serialLog: runDirectory.appendingPathComponent("serial.log"),
      shares: state.shares ?? [])
    try await vm.start()
    let probe = try await vm.connectToAgent(port: state.agentPort, timeout: bootTimeout)
    probe.close()
    FileManager.default.createFile(atPath: state.readyPath, contents: Data())
    listener = try UnixListener(path: state.controlSocketPath)

    signal(SIGTERM, SIG_IGN)
    signal(SIGINT, SIG_IGN)
    signal(SIGHUP, SIG_IGN)
    let sources = [SIGTERM, SIGINT, SIGHUP].map { signum -> DispatchSourceSignal in
      let source = DispatchSource.makeSignalSource(signal: signum, queue: .main)
      source.setEventHandler {
        Task { @MainActor in
          await vm.stop()
          listener.close()
          try? FileManager.default.removeItem(atPath: state.readyPath)
          exit(0)
        }
      }
      source.resume()
      return source
    }
    _ = sources

    Task.detached {
      while true {
        let descriptor: Int32
        do {
          descriptor = try listener.accept()
        } catch {
          return
        }
        Task.detached {
          await handle(descriptor: descriptor, vm: vm, state: state, listener: listener)
        }
      }
    }

    // Keep the process alive while leaving the main actor free: suspending here
    // lets VZ queue callbacks and the handlers' main-actor hops run.
    while true {
      try await Task.sleep(nanoseconds: 60_000_000_000)
    }
  }


  /// SSH-backed host for an unprepared image. It keeps the VM alive and serves
  /// the same control socket, but each exec is an SSH command rather than a
  /// vsock agent request. Output is buffered per command; stdin and signals are
  /// not forwarded yet. This is the M1 stepping stone for #25.
  @MainActor
  static func serveSSH(runDirectory: URL, bootTimeout: Double) async throws {
    let state = try RunState.load(from: runDirectory)
    let vm = try VirtualMachine(
      directory: runDirectory, macAddress: state.macAddress,
      serialLog: runDirectory.appendingPathComponent("serial.log"),
      shares: state.shares ?? [])
    do {
      try await vm.start()
      let host: String
      do {
        host = try GuestNetwork.waitForSSH(mac: state.macAddress, timeout: bootTimeout)
      } catch {
        let serial = (try? String(contentsOf: runDirectory
          .appendingPathComponent("serial.log"), encoding: .utf8)) ?? ""
        throw RuntimeError.network(
          "\(error); VM state: \(vm.currentState); serial tail: "
            + String(serial.suffix(400)).trimmingCharacters(in: .whitespacesAndNewlines))
      }
      var current = state
      current.guestIP = host
      try? current.save()
      let password = sshPassword(runDirectory: runDirectory)
      let runner = SSHRunner(user: "admin", password: password)
      let sudo = (try? runner.run(
        host: host, command: ["sudo", "-n", "true"], timeout: 15))?.status == 0
      if let shares = state.shares, !shares.isEmpty {
        for failure in mountSSHShares(
          runner: runner, host: host, shares: shares, sudo: sudo) {
          debug(failure)
        }
      }
      FileManager.default.createFile(atPath: state.readyPath, contents: Data())
      let listener = try UnixListener(path: state.controlSocketPath)
      debug("ssh run ready at \(host)")

      signal(SIGTERM, SIG_IGN)
      signal(SIGINT, SIG_IGN)
      signal(SIGHUP, SIG_IGN)
      let sources = [SIGTERM, SIGINT, SIGHUP].map { signum -> DispatchSourceSignal in
        let source = DispatchSource.makeSignalSource(signal: signum, queue: .main)
        source.setEventHandler {
          Task { @MainActor in
            await vm.stop()
            listener.close()
            try? FileManager.default.removeItem(atPath: state.readyPath)
            exit(0)
          }
        }
        source.resume()
        return source
      }
      _ = sources

      Task.detached {
        while true {
          let descriptor: Int32
          do {
            descriptor = try listener.accept()
          } catch {
            return
          }
          Task.detached {
            await handleSSH(
              descriptor: descriptor, vm: vm, state: current, listener: listener,
              runner: runner, host: host, sudo: sudo)
          }
        }
      }
      while true {
        try await Task.sleep(nanoseconds: 60_000_000_000)
      }
    } catch {
      await vm.stop()
      throw error
    }
  }

  static func sshPassword(runDirectory: URL) -> String {
    let url = runDirectory.appendingPathComponent("ssh-password")
    if let text = try? String(contentsOf: url, encoding: .utf8) {
      return text.trimmingCharacters(in: .newlines)
    }
    return ProcessInfo.processInfo.environment["PACA_GUEST_PASSWORD"] ?? "admin"
  }

  static func mountSSHShares(
    runner: SSHRunner, host: String, shares: [ShareSpec], sudo: Bool
  ) -> [String] {
    let uname = try? runner.run(host: host, command: ["uname", "-s"], timeout: 15)
    let linux = (uname?.stdout ?? "").contains("Linux")
    var failures: [String] = []
    for share in shares {
      let q = SSHRunner.shellQuote
      let prefix = sudo ? "sudo -n " : ""
      let mount = linux
        ? "\(prefix)mkdir -p \(q(share.mountPoint))"
          + " && \(prefix)mount -t virtiofs \(share.readOnly ? "-o ro " : "")\(q(share.tag)) \(q(share.mountPoint))"
        : "\(prefix)/bin/mkdir -p \(q(share.mountPoint))"
          + " && \(prefix)/sbin/mount_virtiofs \(share.readOnly ? "-r " : "")\(q(share.tag)) \(q(share.mountPoint))"
      guard let result = try? runner.run(
        host: host, command: ["/bin/sh", "-c", mount], timeout: 60) else {
        failures.append("could not mount share \(share.tag)")
        continue
      }
      if result.status != 0 {
        failures.append(
          "could not mount share \(share.tag): "
            + result.stderr.trimmingCharacters(in: .whitespacesAndNewlines))
      }
    }
    return failures
  }

  static func sshScript(_ request: ExecRequest, sudo: Bool) throws -> [String] {
    guard !request.command.isEmpty else {
      throw RuntimeError.ssh("empty command")
    }
    var lines: [String] = []
    if let cwd = request.cwd {
      lines.append("cd \(SSHRunner.shellQuote(cwd))")
    }
    for key in (request.environment ?? [:]).keys.sorted() {
      let allowed = key.first.map { $0 == "_" || $0.isLetter } == true
        && key.allSatisfy { $0 == "_" || $0.isLetter || $0.isNumber }
      guard allowed else {
        throw RuntimeError.ssh("invalid environment name '\(key)'")
      }
      lines.append("export \(key)=\(SSHRunner.shellQuote(request.environment![key]!))")
    }
    lines.append(request.command.map(SSHRunner.shellQuote).joined(separator: " "))
    let body = lines.joined(separator: "\n")
    if sudo {
      var user = request.user?.trimmingCharacters(in: .whitespaces) ?? "root"
      if !user.isEmpty, Int(user) != nil { user = "#\(user)" }
      if user.isEmpty { user = "root" }
      return ["sudo", "-n", "-H", "-u", user, "/bin/sh", "-c", body]
    }
    return ["/bin/sh", "-c", body]
  }

  static func handleSSH(
    descriptor: Int32, vm: VirtualMachine, state: RunState, listener: UnixListener,
    runner: SSHRunner, host: String, sudo: Bool
  ) async {
    let control = FrameSocket(fd: descriptor)
    debug("ssh control connection")
    defer { control.close() }
    do {
      let frame = try control.readFrame()
      switch frame.type {
      case .status:
        let running = await vm.isRunning
        let current = (try? RunState.load(from: state.directoryURL)) ?? state
        try control.writeJSON(.status, StatusMessage(
          name: state.name, image: state.image, pid: getpid(),
          agentPort: state.agentPort, running: running, ready: true,
          guestIP: current.guestIP))
      case .network:
        let current = (try? RunState.load(from: state.directoryURL)) ?? state
        let failures = await startPortForwards(current.publish ?? [], state: current)
        try control.writeJSON(.network, NetworkMessage(
          address: current.guestIP, errors: failures.isEmpty ? nil : failures))
      case .stop:
        await vm.stop()
        try? control.writeJSON(.exit, ExitMessage(status: 0))
        listener.close()
        try? FileManager.default.removeItem(atPath: state.readyPath)
        exit(0)
      case .exec:
        let request = try JSONDecoder().decode(ExecRequest.self, from: frame.payload)
        let command = try sshScript(request, sudo: sudo)
        debug("ssh exec \(request.command.first ?? "?")")
        let result = try runner.run(host: host, command: command, timeout: 24 * 3600)
        if !result.stdout.isEmpty {
          try? control.writeFrame(Frame(type: .stdout, payload: Data(result.stdout.utf8)))
        }
        if !result.stderr.isEmpty {
          try? control.writeFrame(Frame(type: .stderr, payload: Data(result.stderr.utf8)))
        }
        try? control.writeJSON(.exit, ExitMessage(status: result.status))
      case .start:
        throw RuntimeError.ssh("start is not supported for SSH runs")
      default:
        throw RuntimeError.vm("unsupported control frame \(frame.type)")
      }
    } catch {
      try? control.writeJSON(.error, ErrorMessage(message: "\(error)"))
    }
  }

  @MainActor
  static func startPortForwards(_ mappings: [String], state: RunState) -> [String] {
    var failures: [String] = []
    for mapping in mappings {
      let parts = mapping.split(separator: ":")
      guard parts.count == 2, let hostPort = UInt16(parts[0]),
            let guestPort = UInt16(parts[1]) else {
        debug("ignoring invalid publish mapping \(mapping)")
        failures.append("invalid mapping '\(mapping)'")
        continue
      }
      do {
        let proxy = try TCPProxy(listenPort: hostPort, targetPort: guestPort) {
          let current = (try? RunState.load(from: state.directoryURL)) ?? state
          return current.guestIP.map { ($0, guestPort) }
        }
        proxy.start()
        debug("publishing 127.0.0.1:\(hostPort) -> guest:\(guestPort)")
      } catch {
        debug("could not publish \(mapping): \(error)")
        failures.append("could not publish \(mapping): \(error)")
      }
    }
    return failures
  }

  final class FileSink: @unchecked Sendable {
    enum Stream { case stdout, stderr }
    private let lock = NSLock()
    private var handles: [Stream: FileHandle] = [:]

    init(stdout: String, stderr: String) throws {
      for (path, stream) in [(stdout, Stream.stdout), (stderr, Stream.stderr)] {
        FileManager.default.createFile(atPath: path, contents: nil)
        handles[stream] = try FileHandle(forWritingTo: URL(fileURLWithPath: path))
      }
    }

    func write(_ data: Data, to stream: Stream) {
      lock.lock()
      defer { lock.unlock() }
      handles[stream]?.write(data)
    }

    func close() {
      lock.lock()
      defer { lock.unlock() }
      for handle in handles.values { try? handle.close() }
      handles.removeAll()
    }
  }

  static func debug(_ message: String) {
    guard ProcessInfo.processInfo.environment["PACA_DEBUG"] != nil else { return }
    FileHandle.standardError.write(Data("vmhost: \(message)\n".utf8))
  }

  static func handle(
    descriptor: Int32, vm: VirtualMachine, state: RunState, listener: UnixListener
  ) async {
    let control = FrameSocket(fd: descriptor)
    debug("control connection")
    defer { control.close() }
    do {
      let frame = try control.readFrame()
      debug("control frame \(frame.type)")
      switch frame.type {
      case .status:
        let running = await vm.isRunning
        let current = (try? RunState.load(from: state.directoryURL)) ?? state
        let status = StatusMessage(
          name: state.name, image: state.image, pid: getpid(),
          agentPort: state.agentPort, running: running, ready: true,
          guestIP: current.guestIP)
        try control.writeJSON(.status, status)

      case .network:
        let client = try await vm.connectToAgent(port: state.agentPort, timeout: 60)
        let address = GuestNetwork.staticAddress(seed: "run:\(state.name)")
        let configured = await GuestNetwork.configure(client: client, address: address)
        client.close()
        var failures: [String] = []
        if configured {
          var current = state
          current.guestIP = address
          try? current.save()
          debug("guest IP \(address)")
          if let mappings = current.publish, !mappings.isEmpty {
            failures += await startPortForwards(mappings, state: current)
          }
        } else {
          debug("guest network: could not configure en0")
        }
        if let shares = state.shares, !shares.isEmpty {
          do {
            let mountClient = try await vm.connectToAgent(port: state.agentPort, timeout: 60)
            failures += await GuestNetwork.mount(client: mountClient, shares: shares)
            mountClient.close()
          } catch {
            failures.append("could not mount shares: \(error)")
          }
        }
        try control.writeJSON(.network, NetworkMessage(
          address: configured ? address : nil,
          errors: failures.isEmpty ? nil : failures))

      case .start:
        let request = try JSONDecoder().decode(StartMessage.self, from: frame.payload)
        let current = (try? RunState.load(from: state.directoryURL)) ?? state
        if current.mainStarted == true {
          throw RuntimeError.vm("main process has already been started")
        }
        try? RunState.update(at: state.directoryURL) {
          $0.mainStarted = true
          $0.mainPID = nil
          $0.mainExit = nil
        }
        let client = try await vm.connectToAgent(port: state.agentPort, timeout: 60)
        let sink = try FileSink(stdout: request.stdout, stderr: request.stderr)
        let directory = state.directoryURL
        Task.detached {
          do {
            let status = try await client.exec(
              command: request.command, cwd: request.cwd,
              environment: request.environment, timeout: 30 * 24 * 3600,
              user: request.user,
              onPID: { pid in
                try? RunState.update(at: directory) { $0.mainPID = pid }
              },
              onStdout: { sink.write($0, to: .stdout) },
              onStderr: { sink.write($0, to: .stderr) })
            try? RunState.update(at: directory) { $0.mainExit = status }
          } catch {
            try? RunState.update(at: directory) {
              $0.mainExit = $0.mainExit ?? -1
            }
          }
          sink.close()
          client.close()
        }
        var pid: Int32?
        for _ in 0..<100 {
          if let latest = try? RunState.load(from: directory),
             let known = latest.mainPID {
            pid = known
            break
          }
          try? await Task.sleep(nanoseconds: 50_000_000)
        }
        try control.writeJSON(.started, StartedMessage(pid: pid))

      case .stop:
        await vm.stop()
        try? control.writeJSON(.exit, ExitMessage(status: 0))
        listener.close()
        try? FileManager.default.removeItem(atPath: state.readyPath)
        exit(0)

      case .exec:
        let request = try JSONDecoder().decode(ExecRequest.self, from: frame.payload)
        debug("agent connect for exec")
        let client = try await vm.connectToAgent(port: state.agentPort, timeout: 60)
        debug("agent connected")
        // A control reader carries signals and notices when the CLI dies.
        let reader = Task.detached {
          while true {
            let incoming: Frame
            do {
              incoming = try control.readFrame()
            } catch {
              // Client vanished: closing the agent connection makes the agent
              // terminate the child.
              client.close()
              return
            }
            debug("control reader frame \(incoming.type)")
            if incoming.type == .stdin {
              try? client.sendStdin(incoming.payload)
            } else if incoming.type == .stdinEnd {
              try? client.closeStdin()
            } else if incoming.type == .signal,
               let message = try? JSONDecoder().decode(SignalMessage.self, from: incoming.payload) {
              if ProcessInfo.processInfo.environment["PACA_DEBUG"] != nil {
                FileHandle.standardError.write(Data("vmhost: forwarding signal \(message.signal)\n".utf8))
              }
              do { try client.sendSignal(message.signal) } catch {
                FileHandle.standardError.write(Data("vmhost: signal failed: \(error)\n".utf8))
              }
            }
          }
        }
        do {
          let status = try await client.exec(
            command: request.command, cwd: request.cwd, environment: request.environment,
            timeout: 24 * 3600, stdinOpen: request.stdin == true, user: request.user,
            onStdout: { try? control.writeFrame(Frame(type: .stdout, payload: $0)) },
            onStderr: { try? control.writeFrame(Frame(type: .stderr, payload: $0)) })
          reader.cancel()
          client.close()
          try? control.writeJSON(.exit, ExitMessage(status: status))
        } catch {
          reader.cancel()
          client.close()
          throw error
        }

      default:
        throw RuntimeError.vm("unsupported control frame \(frame.type)")
      }
    } catch {
      try? control.writeJSON(.error, ErrorMessage(message: "\(error)"))
    }
  }
}
