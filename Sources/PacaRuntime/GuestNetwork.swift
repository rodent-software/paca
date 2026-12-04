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
