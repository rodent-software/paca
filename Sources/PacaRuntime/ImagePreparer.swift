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
    if let existing = marker(in: imageDirectory) {
      if !force {
        throw RuntimeError.image(
          "\(image) is already prepared; use --force to reinstall the agent")
      }
      do {
        return try await refreshViaAgent(
          image: image, home: home, agentBinary: agentBinary, port: port,
          timeout: timeout, keep: keep, existing: existing)
      } catch {
        FileHandle.standardError.write(Data((
          "agent refresh failed (\(error)); falling back to SSH\n").utf8))
      }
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
      try writeMarker(marker, to: imageDirectory)
      RunSession.finish(runDirectory, keep: keep)
      return marker
    } catch {
      if let machine { await machine.stop() }
      RunSession.finish(runDirectory, keep: keep)
      throw error
    }
  }

  /// Reinstalls the agent on an already-prepared image over the existing agent:
  /// boot a clone, upload the binary through the control socket, restart
  /// launchd, self-test, clean shutdown, promote. No SSH, DHCP or host mounts.
  @MainActor
  static func refreshViaAgent(
    image: String,
    home: URL,
    agentBinary: URL,
    port: UInt32,
    timeout: Double,
    keep: Bool,
    existing: PreparedAgent
  ) async throws -> PreparedAgent {
    let runsDirectory = home.appendingPathComponent("runs", isDirectory: true)
    try FileManager.default.createDirectory(at: runsDirectory, withIntermediateDirectories: true)
    let name = "prepare-\(RunSession.runID())"
    var state = try await SessionCreate.create(
      image: image, name: name, home: home,
      bootTimeout: min(timeout, 240), configureNetwork: false)
    let runDirectory = state.directoryURL

    func connect() throws -> ControlClient {
      try ControlClient.connect(runDirectory: runDirectory, timeout: 10)
    }

    func probeUID() -> String? {
      guard let client = try? connect() else { return nil }
      defer { client.close() }
      var output = Data()
      let status = try? client.exec(
        command: ["/usr/bin/id", "-u"], timeout: 20,
        onStdout: { output.append($0) }, onStderr: { _ in })
      guard status == 0 else { return nil }
      return String(data: output, encoding: .utf8)?
        .trimmingCharacters(in: .whitespacesAndNewlines)
    }

    func shutdown() async {
      if let client = try? connect() {
        _ = try? client.exec(
          command: ["/sbin/shutdown", "-h", "now"], timeout: 15,
          onStdout: { _ in }, onStderr: { _ in })
        client.close()
      }
      // Give launchd and the filesystem time to settle before stopping the VM.
      try? await Task.sleep(nanoseconds: 10_000_000_000)
      if state.isAlive, let client = try? connect() {
        try? client.stop()
        client.close()
      }
      let deadline = Date().addingTimeInterval(60)
      while state.isAlive && Date() < deadline {
        try? await Task.sleep(nanoseconds: 250_000_000)
      }
    }

    do {
      FileHandle.standardError.write(Data(
        ("refreshing agent on \(image) over the existing agent\n").utf8))
      let attributes = try FileManager.default.attributesOfItem(atPath: agentBinary.path)
      let expectedSize = (attributes[.size] as? NSNumber)?.intValue ?? -1
      guard expectedSize > 0 else {
        throw RuntimeError.image("agent binary is empty: \(agentBinary.path)")
      }

      let upload = try connect()
      let handle = try FileHandle(forReadingFrom: agentBinary)
      var stdout = Data()
      var stderr = Data()
      let status: Int32
      do {
        status = try upload.exec(
          command: ["/bin/sh", "-c",
            "umask 022; cat > /tmp/paca-agent.new && chmod 0755 /tmp/paca-agent.new "
              + "&& /usr/bin/stat -f %z /tmp/paca-agent.new"],
          timeout: 180, stdin: handle,
          onStdout: { stdout.append($0) }, onStderr: { stderr.append($0) })
      } catch {
        upload.close()
        try? handle.close()
        throw error
      }
      upload.close()
      try? handle.close()
      let uploaded = Int(String(data: stdout, encoding: .utf8)?
        .trimmingCharacters(in: .whitespacesAndNewlines) ?? "") ?? -1
      guard status == 0, uploaded == expectedSize else {
        throw RuntimeError.vm(
          "agent upload failed (status \(status), size \(uploaded) of \(expectedSize)): "
            + (String(data: stderr, encoding: .utf8) ?? ""))
      }

      // Replacing a running binary through rename is atomic; kickstart then
      // kills the old process, so the connection drops (expected).
      if let install = try? connect() {
        _ = try? install.exec(
          command: ["/bin/sh", "-c",
            "mv /tmp/paca-agent.new \(agentDestination) "
              + "&& /bin/launchctl kickstart -k system/\(launchdLabel)"],
          timeout: 30, onStdout: { _ in }, onStderr: { _ in })
        install.close()
      }

      let deadline = Date().addingTimeInterval(90)
      var ready = false
      while Date() < deadline {
        if probeUID() == "0" { ready = true; break }
        try? await Task.sleep(nanoseconds: 1_000_000_000)
      }
      guard ready else {
        throw RuntimeError.vm("agent did not come back after restart")
      }

      if let synthetic = try? connect() {
        _ = try? synthetic.exec(
          command: ["/bin/sh", "-c", syntheticScript], timeout: 30,
          onStdout: { _ in }, onStderr: { _ in })
        synthetic.close()
      }

      await shutdown()
      guard !state.isAlive else {
        throw RuntimeError.vm("guest did not shut down; image not promoted")
      }

      try promote(from: runDirectory, to: imageDirectoryURL(home: home, image: image))
      var marker = existing
      marker.protocolVersion = pacaAgentProtocolVersion
      marker.port = port
      marker.installedAt = ISO8601DateFormatter.pacaOCI.string(from: Date())
      try writeMarker(marker, to: imageDirectoryURL(home: home, image: image))
      state.guestIP = nil
      RunSession.finish(runDirectory, keep: keep)
      return marker
    } catch {
      await shutdown()
      RunSession.finish(runDirectory, keep: keep)
      throw error
    }
  }

  static func imageDirectoryURL(home: URL, image: String) -> URL {
    home.appendingPathComponent("vms", isDirectory: true)
      .appendingPathComponent(image, isDirectory: true)
  }

  static func writeMarker(_ marker: PreparedAgent, to directory: URL) throws {
    let encoder = JSONEncoder()
    encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
    try encoder.encode(marker).write(to: directory.appendingPathComponent(markerName))
  }

  /// Top-level directories Vole-style macOS jobs mount their shares on. macOS
  /// seals `/`, so they are created by the synthetic.conf mechanism on the next
  /// boot; the agent then finds an existing mount point.
  static let syntheticDirectories = ["workspace", "cache", "run"]

  static let syntheticScript = """
    set -eu
    conf=/etc/synthetic.conf
    for name in workspace cache; do
      if ! /usr/bin/grep -Eq "^${name}([[:space:]]|$)" "$conf" 2>/dev/null; then
        printf '%s\\n' "$name" | sudo -n /usr/bin/tee -a "$conf" >/dev/null
      fi
    done
    if /usr/bin/grep -qx run "$conf" 2>/dev/null; then
      sudo -n /usr/bin/sed -i '' '/^run$/d' "$conf"
    fi
    if ! /usr/bin/grep -Eq "^run[[:space:]]+/private/var/run$" "$conf" 2>/dev/null; then
      printf 'run\\t/private/var/run\\n' | sudo -n /usr/bin/tee -a "$conf" >/dev/null
    fi
    """

  static func configureSynthetic(runner: SSHRunner, host: String) throws {
    let result = try runner.run(
      host: host, command: ["/bin/sh", "-c", syntheticScript], timeout: 60)
    guard result.succeeded else {
      throw RuntimeError.ssh("could not configure synthetic directories: \(result.stderr)")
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
    try configureSynthetic(runner: runner, host: host)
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
