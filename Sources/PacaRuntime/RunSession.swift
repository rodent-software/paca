import Foundation
import PacaOCI
import PacaSupport

public struct RunOptions {
  public var image: String
  public var command: [String]
  public var home: URL
  /// Guest user for agent runs; SSH login user when falling back to SSH.
  public var user: String?
  public var password: String
  public var timeout: Double
  public var bootTimeout: Double
  public var keep: Bool
  public var cpuCount: Int?
  public var memoryMiB: Int?
  public var shares: [ShareSpec]

  public init(
    image: String,
    command: [String],
    home: URL = PacaHome.root,
    user: String? = nil,
    password: String,
    timeout: Double = 600,
    bootTimeout: Double = 180,
    keep: Bool = false,
    cpuCount: Int? = nil,
    memoryMiB: Int? = nil,
    shares: [ShareSpec] = []
  ) {
    self.image = image
    self.command = command
    self.home = home
    self.user = user
    self.password = password
    self.timeout = timeout
    self.bootTimeout = bootTimeout
    self.keep = keep
    self.cpuCount = cpuCount
    self.memoryMiB = memoryMiB
    self.shares = shares
  }
}

/// One ephemeral run: clone the image, boot it, execute one command, tear down.
public enum RunSession {
  @MainActor
  public static func run(_ options: RunOptions) async throws -> Int32 {
    let imageDirectory = options.home
      .appendingPathComponent("vms", isDirectory: true)
      .appendingPathComponent(options.image, isDirectory: true)
    for file in ["config.json", "disk.img", "nvram.bin"] {
      guard FileManager.default.fileExists(
        atPath: imageDirectory.appendingPathComponent(file).path) else {
        throw RuntimeError.image(
          "\(options.image) is not an assembled image (missing \(file)); pull it first")
      }
    }
    guard !options.command.isEmpty else {
      throw RuntimeError.vm("no command given; usage: paca run <image> -- <command>")
    }

    let runsDirectory = options.home.appendingPathComponent("runs", isDirectory: true)
    try FileManager.default.createDirectory(at: runsDirectory, withIntermediateDirectories: true)
    let runDirectory = runsDirectory.appendingPathComponent(Self.runID(), isDirectory: true)
    try clone(from: imageDirectory, to: runDirectory)

    var machine: VirtualMachine?
    do {
      var config = try GuestConfig.load(from: runDirectory)
      let mac = MACAddress.randomLocallyAdministered()
      config.macAddress = mac
      try config.save(to: runDirectory)

      let serialLog = runDirectory.appendingPathComponent("serial.log")
      let vm = try VirtualMachine(
        directory: runDirectory, macAddress: mac, cpuCount: options.cpuCount,
        memoryMiB: options.memoryMiB, serialLog: serialLog, shares: options.shares)
      machine = vm
      try await vm.start()

      // Prepared images carry Paca's agent; use it and skip SSH entirely.
      if let agent = ImagePreparation.marker(in: imageDirectory) {
        let client = try await vm.connectToAgent(port: agent.port, timeout: options.bootTimeout)
        if !options.shares.isEmpty {
          let failures = await GuestNetwork.mount(client: client, shares: options.shares)
          if !failures.isEmpty {
            client.close()
            await vm.stop()
            throw RuntimeError.vm(failures.joined(separator: "; "))
          }
        }
        let status = try await client.exec(
          command: options.command,
          timeout: options.timeout, user: options.user,
          onStdout: { FileHandle.standardOutput.write($0) },
          onStderr: { FileHandle.standardError.write($0) })
        client.close()
        await vm.stop()
        finish(runDirectory, keep: options.keep)
        return status
      }

      let host: String
      do {
        host = try GuestNetwork.waitForSSH(mac: mac, timeout: options.bootTimeout)
      } catch {
        let serial = (try? String(contentsOf: serialLog, encoding: .utf8)) ?? ""
        throw RuntimeError.network(
          "\(error); VM state: \(vm.currentState); serial tail: "
            + String(serial.suffix(400)).trimmingCharacters(in: .whitespacesAndNewlines))
      }
      let ssh = SSHRunner(user: options.user ?? "admin", password: options.password)
      let result = try ssh.run(
        host: host, command: options.command, timeout: options.timeout)
      FileHandle.standardOutput.write(Data(result.stdout.utf8))
      FileHandle.standardError.write(Data(result.stderr.utf8))

      await vm.stop()
      finish(runDirectory, keep: options.keep)
      return result.status
    } catch {
      if let machine { await machine.stop() }
      finish(runDirectory, keep: options.keep)
      throw error
    }
  }

  static func clone(from source: URL, to destination: URL) throws {
    // clonefile keeps a run at zero copy cost; fall back to a real copy only if
    // the filesystem cannot clone (and say so).
    let cloned = try Host.run(["/bin/cp", "-c", "-R", source.path, destination.path], timeout: 600)
    if cloned.succeeded { return }
    FileHandle.standardError.write(Data("warning: clonefile failed, copying the image\n".utf8))
    let copied = try Host.run(["/bin/cp", "-R", source.path, destination.path], timeout: 3600)
    guard copied.succeeded else {
      throw RuntimeError.image("could not copy \(source.path): \(copied.combined)")
    }
  }

  static func finish(_ runDirectory: URL, keep: Bool) {
    if keep {
      print("run directory kept at \(runDirectory.path)")
      return
    }
    try? FileManager.default.removeItem(at: runDirectory)
  }

  static func runID() -> String {
    let formatter = DateFormatter()
    formatter.dateFormat = "yyyyMMdd-HHmmss"
    formatter.timeZone = TimeZone(secondsFromGMT: 0)
    let suffix = UUID().uuidString.prefix(6).lowercased()
    return "\(formatter.string(from: Date()))-\(suffix)"
  }
}
