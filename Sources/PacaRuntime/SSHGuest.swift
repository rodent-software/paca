import Foundation
import PacaSupport

/// Executes commands in a running guest over SSH.
///
/// This is the R0 stopgap, not the destination: R1 replaces it with Paca's own
/// agent over vsock, at which point passwords and SSH configuration stop
/// mattering. Until then it is explicit: user and password come from options,
/// and the images we target ship with a known default account.
public struct SSHRunner {
  public var user: String
  public var password: String
  public var port: Int

  public init(user: String = "admin", password: String, port: Int = 22) {
    self.user = user
    self.password = password
    self.port = port
  }

  public func run(
    host: String, command: [String], timeout: Double = 600, stdin: URL? = nil
  ) throws -> CommandResult {
    let remote = command.map(Self.shellQuote).joined(separator: " ")
    let script = try writeAskpass()
    defer { try? FileManager.default.removeItem(at: script.deletingLastPathComponent()) }

    let environment = [
      "SSH_ASKPASS": script.path,
      "SSH_ASKPASS_REQUIRE": "force",
      "DISPLAY": ":0",
      "PACA_SSH_PASSWORD": password,
    ]
    let argv = [
      "/usr/bin/ssh",
      "-o", "StrictHostKeyChecking=no",
      "-o", "UserKnownHostsFile=/dev/null",
      "-o", "PreferredAuthentications=password",
      "-o", "PubkeyAuthentication=no",
      "-o", "ConnectTimeout=10",
      "-o", "LogLevel=ERROR",
      "-p", String(port),
      "\(user)@\(host)",
      remote,
    ]
    let result = try Host.run(argv, env: environment, stdin: stdin, timeout: timeout)
    if result.status == 255 {
      // 255 is SSH's own failure (auth, connection), not the remote command's.
      throw RuntimeError.ssh(
        result.stderr.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
          ? "ssh exited 255" : result.stderr.trimmingCharacters(in: .whitespacesAndNewlines))
    }
    return result
  }

  /// Single-quotes one remote argument so the guest shell sees it unchanged.
  public static func shellQuote(_ value: String) -> String {
    "'" + value.replacingOccurrences(of: "'", with: "'\\''") + "'"
  }

  private func writeAskpass() throws -> URL {
    let directory = FileManager.default.temporaryDirectory
      .appendingPathComponent("paca-ssh-\(UUID().uuidString)", isDirectory: true)
    try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
    let script = directory.appendingPathComponent("askpass")
    let contents = "#!/bin/sh\nprintf '%s\\n' \"$PACA_SSH_PASSWORD\"\n"
    try Data(contents.utf8).write(to: script)
    try FileManager.default.setAttributes(
      [.posixPermissions: 0o700], ofItemAtPath: script.path)
    return script
  }
}
