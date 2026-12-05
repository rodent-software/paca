import Foundation
import PacaOCI
import PacaProtocol
import PacaSupport

/// Marker written into a prepared image directory.
public struct PreparedAgent: Codable {
  public var protocolVersion: Int
  public var port: UInt32
  public var user: String
  public var installedAt: String
  public var agentPath: String
  public var guestOS: String
}

/// Installs Paca's guest agent into an assembled image.
///
/// R1 installs from inside the guest on a throwaway clone: boot it with the SSH
/// stopgap, install the agent as root (the target images grant the default
/// account passwordless sudo), prove the agent answers over vsock, shut the
/// guest down, then promote the clone's disk and NVRAM back into the image. That
/// avoids host-side mounts and root ownership problems, and leaves the image
/// booting straight into an agent.
public enum ImagePreparation {
  public static let markerName = "agent.json"
  public static let agentDestination = "/usr/local/bin/paca-agent"
  public static let launchdLabel = "dev.paca.agent"

  public static func marker(in imageDirectory: URL) -> PreparedAgent? {
    let url = imageDirectory.appendingPathComponent(markerName)
    guard let data = try? Data(contentsOf: url) else { return nil }
    return try? JSONDecoder().decode(PreparedAgent.self, from: data)
  }

  @MainActor
  public static func prepare(
    image: String,
    home: URL = PacaHome.root,
    password: String,
    agentBinary: URL,
    port: UInt32 = pacaAgentDefaultPort,
    timeout: Double = 600,
    keep: Bool = false,
    force: Bool = false
  ) async throws -> PreparedAgent {
    var lastError: Error?
    // Guest networking occasionally fails to come up on a cold boot (no DHCP
    // lease after the guest reached login). One clean retry turns that from a
    // failed prepare into a slower one.
    for attempt in 1...2 {
      do {
        return try await attemptPrepare(
          image: image, home: home, password: password, agentBinary: agentBinary,
          port: port, timeout: timeout, keep: keep, force: force)
      } catch {
        lastError = error
        FileHandle.standardError.write(Data((
          "prepare attempt \(attempt) failed: \(error)\n").utf8))
        if attempt == 1 { try? await Task.sleep(nanoseconds: 3_000_000_000) }
      }
    }
    throw lastError ?? RuntimeError.vm("preparation failed")
  }

  @MainActor
  static func attemptPrepare(
    image: String,
    home: URL,
    password: String,
    agentBinary: URL,
    port: UInt32,
    timeout: Double,
    keep: Bool,
    force: Bool
  ) async throws -> PreparedAgent {
    let imageDirectory = home
      .appendingPathComponent("vms", isDirectory: true)
      .appendingPathComponent(image, isDirectory: true)
    for file in ["config.json", "disk.img", "nvram.bin"] {
      guard FileManager.default.fileExists(
        atPath: imageDirectory.appendingPathComponent(file).path) else {
        throw RuntimeError.image("\(image) is not an assembled image (missing \(file))")
      }
    }
    guard FileManager.default.isExecutableFile(atPath: agentBinary.path) else {
      throw RuntimeError.image(
        "agent binary not found at \(agentBinary.path); build it with Scripts/build.sh")
    }
    if marker(in: imageDirectory) != nil && !force {
      throw RuntimeError.image("\(image) is already prepared; use --force to reinstall the agent")
    }

    let runsDirectory = home.appendingPathComponent("runs", isDirectory: true)
    try FileManager.default.createDirectory(at: runsDirectory, withIntermediateDirectories: true)
    let runDirectory = runsDirectory.appendingPathComponent(
      "prepare-\(RunSession.runID())", isDirectory: true)
    try RunSession.clone(from: imageDirectory, to: runDirectory)

    var machine: VirtualMachine?
    do {
      var config = try GuestConfig.load(from: runDirectory)
      let mac = MACAddress.stable(seed: "prepare:\(image)")
      config.macAddress = mac
      try config.save(to: runDirectory)

      let serialLog = runDirectory.appendingPathComponent("serial.log")
      let vm = try VirtualMachine(
        directory: runDirectory, macAddress: mac, serialLog: serialLog)
      machine = vm
      try await vm.start()

      let host = try GuestNetwork.waitForSSH(mac: mac, timeout: timeout)
      let runner = SSHRunner(user: "admin", password: password)
      let arch = try runner.run(host: host, command: ["/usr/bin/uname", "-m"], timeout: 30)
      guard arch.succeeded else {
        throw RuntimeError.ssh("guest shell did not answer: \(arch.stderr)")
      }
      try install(runner: runner, host: host, agentBinary: agentBinary, port: port)

      // Prove the agent answers and runs as root before persisting the image.
      let client = try await vm.connectToAgent(port: port, timeout: 60)
      var uid = Data()
      let status = try await client.exec(
        command: ["/usr/bin/id", "-u"], timeout: 30,
        onStdout: { uid.append($0) }, onStderr: { _ in })
      client.close()
      let uidText = String(data: uid, encoding: .utf8)?
        .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
      guard status == 0, uidText == "0" else {
        let log = try? runner.run(
          host: host, command: ["/bin/sh", "-c", "sudo -n /bin/cat /var/log/paca-agent.log 2>/dev/null | tail -20"],
          timeout: 30)
        throw RuntimeError.vm(
          "agent self-test failed (status \(status), uid \(uidText)); agent log: "
            + (log?.stdout ?? ""))
      }

      // Clean shutdown so the promoted disk is consistent.
      _ = try? runner.run(
        host: host, command: ["/bin/sh", "-c", "sudo -n /sbin/shutdown -h now"], timeout: 30)
      let deadline = Date().addingTimeInterval(180)
      while vm.isRunning && Date() < deadline {
        try await Task.sleep(nanoseconds: 500_000_000)
      }
      if vm.isRunning {
        throw RuntimeError.vm("guest did not shut down; image not promoted")
      }
      machine = nil

      try promote(from: runDirectory, to: imageDirectory)
      let marker = PreparedAgent(
        protocolVersion: pacaAgentProtocolVersion,
        port: port,
        user: "root",
        installedAt: ISO8601DateFormatter.pacaOCI.string(from: Date()),
        agentPath: agentDestination,
        guestOS: config.os)
      let encoder = JSONEncoder()
      encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
      try encoder.encode(marker).write(
        to: imageDirectory.appendingPathComponent(markerName))
      RunSession.finish(runDirectory, keep: keep)
      return marker
    } catch {
      if let machine { await machine.stop() }
      RunSession.finish(runDirectory, keep: keep)
      throw error
    }
  }

  static func install(
    runner: SSHRunner, host: String, agentBinary: URL, port: UInt32
  ) throws {
    let plist = launchdPlist(port: port)
    let plistURL = FileManager.default.temporaryDirectory
      .appendingPathComponent("dev.paca.agent.\(UUID().uuidString).plist")
    defer { try? FileManager.default.removeItem(at: plistURL) }
    try Data(plist.utf8).write(to: plistURL)

    @discardableResult
    func sudo(_ command: String, timeout: Double = 120) throws -> CommandResult {
      let result = try runner.run(
        host: host, command: ["/bin/sh", "-c", "sudo -n \(command)"], timeout: timeout)
      guard result.succeeded else {
        throw RuntimeError.ssh("sudo \(command) failed: \(result.stderr)")
      }
      return result
    }

    func upload(_ local: URL, to remote: String) throws {
      let result = try runner.run(
        host: host, command: ["/bin/sh", "-c", "cat > \(remote)"], timeout: 600,
        stdin: local)
      guard result.succeeded else {
        throw RuntimeError.ssh("upload to \(remote) failed: \(result.stderr)")
      }
    }

    try upload(agentBinary, to: "/tmp/paca-agent")
    try sudo("/usr/bin/install -m 0755 -o root -g wheel /tmp/paca-agent \(agentDestination)")

    try upload(plistURL, to: "/tmp/dev.paca.agent.plist")
    try sudo(
      "/usr/bin/install -m 0644 -o root -g wheel /tmp/dev.paca.agent.plist "
        + "/Library/LaunchDaemons/dev.paca.agent.plist")

    _ = try? runner.run(
      host: host,
      command: ["/bin/sh", "-c", "sudo -n /bin/launchctl bootout system/\(launchdLabel) 2>/dev/null || true"],
      timeout: 30)
    try sudo(
      "/bin/launchctl bootstrap system /Library/LaunchDaemons/dev.paca.agent.plist")
  }

  static func launchdPlist(port: UInt32) -> String {
    """
    <?xml version="1.0" encoding="UTF-8"?>
    <!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" \
    "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
    <plist version="1.0">
    <dict>
      <key>Label</key>
      <string>\(launchdLabel)</string>
      <key>ProgramArguments</key>
      <array>
        <string>\(agentDestination)</string>
        <string>--port</string>
        <string>\(port)</string>
      </array>
      <key>RunAtLoad</key>
      <true/>
      <key>KeepAlive</key>
      <true/>
      <key>ProcessType</key>
      <string>Interactive</string>
      <key>StandardOutPath</key>
      <string>/var/log/paca-agent.log</string>
      <key>StandardErrorPath</key>
      <string>/var/log/paca-agent.log</string>
    </dict>
    </plist>
    """
  }

  static func promote(from runDirectory: URL, to imageDirectory: URL) throws {
    for name in ["disk.img", "nvram.bin"] {
      let source = runDirectory.appendingPathComponent(name)
      let destination = imageDirectory.appendingPathComponent(name)
      try? FileManager.default.removeItem(at: destination)
      try FileManager.default.moveItem(at: source, to: destination)
    }
  }
}
