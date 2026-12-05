import CryptoKit
import Foundation
import PacaSupport

public enum GuestNetwork {
  /// Parses the host's DHCP lease database for the newest lease with this MAC.
  /// The database appends, so the last match is the most recent boot.
  public static func parseLease(_ text: String, mac: String) -> String? {
    let wanted = mac.lowercased().replacingOccurrences(of: ":", with: "")
    var found: String?
    for block in text.components(separatedBy: "}") {
      let fields = block.components(separatedBy: "\n")
      let hardwareLine = fields.first { $0.contains("hw_address=") } ?? ""
      let addressLine = fields.first { $0.contains("ip_address=") } ?? ""
      let hardware = hardwareLine
        .replacingOccurrences(of: ":", with: "")
        .replacingOccurrences(of: " ", with: "")
        .lowercased()
      guard let address = addressLine.split(separator: "=").last.map(String.init) else {
        continue
      }
      if hardware.contains(wanted) { found = address }
    }
    return found
  }

  public static func findIP(mac: String) -> String? {
    guard let leases = try? String(contentsOfFile: "/var/db/dhcpd_leases", encoding: .utf8) else {
      return nil
    }
    return parseLease(leases, mac: mac)
  }

  public static func tcpOpen(_ host: String, port: Int, timeout: Double = 2) -> Bool {
    let result = try? Host.run(
      ["/usr/bin/nc", "-z", "-G", String(Int(timeout)), host, String(port)],
      timeout: timeout + 2)
    return result?.succeeded ?? false
  }

  /// Waits for the guest to get a lease and accept SSH connections.
  public static func waitForSSH(
    mac: String, timeout: Double = 300, poll: Double = 1.0
  ) throws -> String {
    let deadline = Date().addingTimeInterval(timeout)
    var lastAddress: String?
    while Date() < deadline {
      if let address = findIP(mac: mac) {
        lastAddress = address
        if tcpOpen(address, port: 22) {
          return address
        }
      }
      Thread.sleep(forTimeInterval: poll)
    }
    throw RuntimeError.network(
      "guest did not accept SSH within \(Int(timeout))s"
        + (lastAddress.map { " (last address \($0))" } ?? " (no DHCP lease for \(mac))"))
  }
}

extension GuestNetwork {
  /// The host side of the vmnet NAT subnet.
  public static let gateway = "192.168.64.1"
  public static let mask = "255.255.255.0"

  /// A deterministic address for a run, in the high end of the vmnet pool so it
  /// does not race the DHCP range. Probes the host's routing table for a live
  /// owner and linear-probes upward until it finds a free one.
  public static func staticAddress(seed: String) -> String {
    let digest = SHA256.hash(data: Data(seed.utf8))
    let offset = digest.withUnsafeBytes { bytes in
      Int(bytes[0]) << 8 | Int(bytes[1])
    } % 51
    let base = 200
    for step in 0..<51 {
      let octet = base + (offset + step) % 51
      let candidate = "192.168.64.\(octet)"
      if isFree(candidate) { return candidate }
    }
    return "192.168.64.\(base + offset)"
  }

  static func isFree(_ address: String) -> Bool {
    let ping = try? Host.run(
      ["/sbin/ping", "-c", "1", "-W", "300", "-t", "1", address], timeout: 2)
    return !(ping?.succeeded ?? false)
  }

  /// Assigns a manual address through a single guest exec. The agent serves one
  /// request per connection, so the retry/verify loop runs in the guest. en0 is
  /// still coming up for the first seconds and DHCP can reset it when a lease
  /// lands, so re-apply until the address survives two checks.
  public static func configure(
    client: GuestAgentClient, address: String, timeout: Double = 90
  ) async -> Bool {
    let script = """
      count=0
      for i in $(seq 1 55); do
        /sbin/ifconfig en0 inet \(address) netmask \(mask) >/dev/null 2>&1
        if /sbin/ifconfig en0 | /usr/bin/awk '/inet /{print $2}' | /usr/bin/grep -qx '\(address)'; then
          count=$((count + 1))
          [ $count -ge 2 ] && break
        else
          count=0
        fi
        sleep 1
      done
      /sbin/route -n add -net default \(gateway) >/dev/null 2>&1
      printf 'nameserver \(gateway)\n' | /usr/bin/tee /etc/resolv.conf >/dev/null
      service=$(/usr/sbin/networksetup -listallnetworkservices 2>/dev/null | /usr/bin/tail -n +2 | /usr/bin/head -1)
      [ -n "$service" ] && /usr/sbin/networksetup -setdnsservers "$service" \(gateway) >/dev/null 2>&1
      true
      /sbin/ifconfig en0 | /usr/bin/awk '/inet /{print $2}'
      """
    var output = Data()
    do {
      _ = try await client.exec(
        command: ["/bin/sh", "-c", script], timeout: timeout,
        onStdout: { output.append($0) }, onStderr: { _ in })
    } catch {
      if ProcessInfo.processInfo.environment["PACA_DEBUG"] != nil {
        FileHandle.standardError.write(Data("guest network: \(error)\n".utf8))
      }
      return false
    }
    let text = String(data: output, encoding: .utf8) ?? ""
    return text.split(separator: "\n").contains(where: { $0 == Substring(address) })
  }

}

extension GuestNetwork {
  /// Mounts the configured virtiofs tags at their mount points. The agent runs
  /// as root and `mount_virtiofs` is part of macOS. Returns failure messages.
  public static func mount(
    client: GuestAgentClient, shares: [ShareSpec]
  ) async -> [String] {
    guard !shares.isEmpty else { return [] }
    let script = shares.map { spec in
      let options = spec.readOnly ? "-r " : ""
      return """
        if /sbin/mount | /usr/bin/grep -Fq \(quote(" on \(spec.mountPoint) (")); then
          echo "ok \(spec.tag)"
        else
          /bin/mkdir -p \(quote(spec.mountPoint)) \
            && /sbin/mount_virtiofs \(options)\(quote(spec.tag)) \(quote(spec.mountPoint)) \
            && echo "ok \(spec.tag)" \
            || echo "fail \(spec.tag)"
        fi
        """
    }.joined(separator: "\n")

    var output = Data()
    var status: Int32 = 0
    do {
      status = try await client.exec(
        command: ["/bin/sh", "-c", script], timeout: 60,
        onStdout: { output.append($0) }, onStderr: { output.append($0) })
    } catch {
      return shares.map { "could not mount \($0.tag): \(error)" }
    }
    let text = String(data: output, encoding: .utf8) ?? ""
    var failures = text.split(separator: "\n")
      .filter { $0.hasPrefix("fail ") }
      .map { "could not mount \($0.dropFirst(5)): \(text.trimmingCharacters(in: .whitespacesAndNewlines))" }
    if failures.isEmpty && status != 0 {
      failures = ["mount_virtiofs failed: \(text.trimmingCharacters(in: .whitespacesAndNewlines))"]
    }
    return failures
  }

  static func quote(_ value: String) -> String {
    "'" + value.replacingOccurrences(of: "'", with: "'\\''") + "'"
  }
}
