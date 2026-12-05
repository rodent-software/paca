import Foundation
import PacaOCI
import PacaProtocol
import PacaSupport

/// Creates a long-lived run: clone the image, start a VM host daemon, wait until
/// the agent is reachable, and return the on-disk state.
public enum SessionCreate {
  @MainActor
  public static func create(
    image: String,
    name requestedName: String? = nil,
    home: URL = PacaHome.root,
    bootTimeout: Double = 180,
    password: String = "admin",
    publish: [String] = [],
    shares: [ShareSpec] = [],
    configureNetwork: Bool = true,
    runsRoot: URL? = nil
  ) async throws -> RunState {
    let imageDirectory = home
      .appendingPathComponent("vms", isDirectory: true)
      .appendingPathComponent(image, isDirectory: true)
    for file in ["config.json", "disk.img", "nvram.bin"] {
      guard FileManager.default.fileExists(
        atPath: imageDirectory.appendingPathComponent(file).path) else {
        throw RuntimeError.image("\(image) is not an assembled image (missing \(file))")
      }
    }
    let marker = ImagePreparation.marker(in: imageDirectory)
    let transport = marker == nil ? "ssh" : "agent"

    let name = requestedName ?? defaultName(image)
    guard RunState.isValidName(name) else {
      throw RuntimeError.image("invalid run name '\(name)'")
    }
    let runsDirectory = (runsRoot ?? home)
      .appendingPathComponent("runs", isDirectory: true)
    try FileManager.default.createDirectory(at: runsDirectory, withIntermediateDirectories: true)
    let runDirectory = runsDirectory.appendingPathComponent(name, isDirectory: true)
    if FileManager.default.fileExists(atPath: runDirectory.path) {
      throw RuntimeError.image("run '\(name)' already exists (use `paca rm \(name)` first)")
    }

    try RunSession.clone(from: imageDirectory, to: runDirectory)
    var config = try GuestConfig.load(from: runDirectory)
    // The SSH fallback has no agent to install a static address, so use a
    // fresh MAC like `paca run` does and let DHCP assign one.
    let mac = transport == "ssh"
      ? MACAddress.randomLocallyAdministered()
      : MACAddress.stable(seed: "run:\(name)")
    config.macAddress = mac
    try config.save(to: runDirectory)

    var state = RunState(
      name: name,
      image: image,
      imageDirectory: imageDirectory.path,
      runDirectory: runDirectory.path,
      createdAt: ISO8601DateFormatter.pacaOCI.string(from: Date()),
      pid: 0,
      macAddress: mac,
      agentPort: marker?.port ?? 0,
      transport: transport,
      publish: publish.isEmpty ? nil : publish,
      shares: shares.isEmpty ? nil : shares)
    try state.save()
    if transport == "ssh" {
      let passwordURL = runDirectory.appendingPathComponent("ssh-password")
      try Data(password.utf8).write(to: passwordURL)
      try FileManager.default.setAttributes(
        [.posixPermissions: 0o600], ofItemAtPath: passwordURL.path)
    }

    let logURL = runDirectory.appendingPathComponent("vmhost.log")
    FileManager.default.createFile(atPath: logURL.path, contents: nil)
    let log = try FileHandle(forWritingTo: logURL)

    guard let executable = Bundle.main.executableURL else {
      throw RuntimeError.vm("cannot locate the paca executable to start the VM host")
    }
    let process = Process()
    process.executableURL = executable
    process.arguments = [
      "__vmhost", "--run-dir", runDirectory.path,
      "--boot-timeout", String(Int(bootTimeout)),
    ]
    process.environment = ProcessInfo.processInfo.environment
      .merging(["PACA_HOME": home.path]) { _, new in new }
    process.standardOutput = log
    process.standardError = log
    process.standardInput = FileHandle.nullDevice
    process.currentDirectoryURL = runDirectory
    try process.run()
    state.pid = process.processIdentifier
    try state.save()

    let deadline = Date().addingTimeInterval(bootTimeout)
    while Date() < deadline {
      if let client = try? ControlClient.connect(runDirectory: runDirectory, timeout: 1) {
        defer { client.close() }
        if (try? client.status()) != nil {
          guard configureNetwork else { return state }
          // One request per control connection: status closed the first one.
          var address: String?
          if let net = try? ControlClient.connect(runDirectory: runDirectory, timeout: 2) {
            let response = try? net.network()
            address = response?.address
            for warning in response?.errors ?? [] {
              FileHandle.standardError.write(Data("paca: warning: \(warning)\n".utf8))
            }
            net.close()
          }
          if let address {
            state.guestIP = address
            try? state.save()
          } else {
            FileHandle.standardError.write(Data(
              "paca: warning: could not configure guest networking for '\(name)'\n".utf8))
          }
          return state
        }
      }
      if !state.isAlive {
        throw RuntimeError.vm(
          "VM host exited during boot; log (\(logURL.path)): "
            + logTail(logURL))
      }
      try await Task.sleep(nanoseconds: 250_000_000)
    }

    _ = try? Host.run(["/bin/kill", "-TERM", String(state.pid)])
    try? FileManager.default.removeItem(at: runDirectory)
    throw RuntimeError.vm(
      "run '\(name)' did not become ready within \(Int(bootTimeout))s; log: "
        + logTail(logURL))
  }

  static func defaultName(_ image: String) -> String {
    let suffix = UUID().uuidString.prefix(6).lowercased()
    return "\(image)-\(suffix)"
  }

  static func logTail(_ url: URL, bytes: UInt64 = 2000) -> String {
    let text = (try? String(contentsOf: url, encoding: .utf8)) ?? ""
    return String(text.suffix(Int(bytes)))
  }
}
