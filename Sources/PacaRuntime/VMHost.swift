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
            timeout: 24 * 3600, stdinOpen: request.stdin == true,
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
