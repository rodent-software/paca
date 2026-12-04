import Foundation
import Virtualization
import PacaSupport

/// Raw `Virtualization.framework` probes. These deliberately bypass tart so the
/// M0 answers do not depend on tart's configuration choices.
public enum RawVZ {
  /// The subset of tart's config.json needed to reconstruct a VZ configuration.
  struct TartVMConfig: Decodable {
    struct Display: Decodable {
      let width: Int
      let height: Int
    }

    let version: Int
    let os: String
    let arch: String
    let cpuCount: Int
    let memorySize: UInt64
    let macAddress: String
    let hardwareModel: String
    let ecid: String
    let display: Display?
  }

  public struct BootResult: Codable {
    public var variant: String
    public var configurationValid: Bool
    public var started: Bool
    public var stateAfterWatch: String
    public var watchedSeconds: Double
    public var hostRSSMiB: Double
    public var diskBytesBefore: UInt64
    public var diskBytesAfter: UInt64
    public var serialBytes: UInt64
    public var serialTail: String
    public var guestIP: String?
    public var sshOpen: Bool
    public var sshSeconds: Double?
    public var windowServerPID: Int?
    public var loginwindowPID: Int?
    public var guestVersion: String
    public var logWindowServerMentions: Int
    public var guestLogExcerpt: String
  }

  public struct RestoreResult: Codable {
    public var variant: String
    public var configurationValid: Bool
    public var saveRestoreSupported: Bool
    public var booted: Bool
    public var saveSeconds: Double
    public var snapshotBytes: UInt64
    public var restoreSeconds: [Double]
    public var resumeSeconds: [Double]
    public var failures: [String]
  }

  public enum RawVZError: Error, CustomStringConvertible {
    case invalid(String)
    public var description: String {
      switch self { case .invalid(let message): return message }
    }
  }

  static func load(_ vmDirectory: URL) throws -> (TartVMConfig, VZMacHardwareModel, VZMacMachineIdentifier) {
    let data = try Data(contentsOf: vmDirectory.appendingPathComponent("config.json"))
    let config = try JSONDecoder().decode(TartVMConfig.self, from: data)
    guard config.os == "darwin" else {
      throw RawVZError.invalid("raw VZ probes only support macOS guests, got \(config.os)")
    }
    guard let hardwareData = Data(base64Encoded: config.hardwareModel),
          let hardwareModel = VZMacHardwareModel(dataRepresentation: hardwareData) else {
      throw RawVZError.invalid("invalid hardwareModel in config.json")
    }
    guard !hardwareModel.isSupported else {
      return (config, hardwareModel, try machineIdentifier(config))
    }
    throw RawVZError.invalid("hardwareModel is not supported by this host macOS")
  }

  static func machineIdentifier(_ config: TartVMConfig) throws -> VZMacMachineIdentifier {
    guard let data = Data(base64Encoded: config.ecid),
          let identifier = VZMacMachineIdentifier(dataRepresentation: data) else {
      throw RawVZError.invalid("invalid ecid in config.json")
    }
    return identifier
  }

  static func makeConfiguration(
    vmDirectory: URL, graphics: Bool, serialLog: URL?
  ) throws -> VZVirtualMachineConfiguration {
    let (config, hardwareModel, machineIdentifier) = try load(vmDirectory)
    let diskURL = vmDirectory.appendingPathComponent("disk.img")
    let nvramURL = vmDirectory.appendingPathComponent("nvram.bin")
    guard FileManager.default.fileExists(atPath: diskURL.path) else {
      throw RawVZError.invalid("missing disk image at \(diskURL.path)")
    }
    guard FileManager.default.fileExists(atPath: nvramURL.path) else {
      throw RawVZError.invalid("missing NVRAM at \(nvramURL.path)")
    }

    let platform = VZMacPlatformConfiguration()
    platform.machineIdentifier = machineIdentifier
    platform.hardwareModel = hardwareModel
    platform.auxiliaryStorage = VZMacAuxiliaryStorage(url: nvramURL)

    let configuration = VZVirtualMachineConfiguration()
    configuration.platform = platform
    configuration.bootLoader = VZMacOSBootLoader()
    configuration.cpuCount = config.cpuCount
    configuration.memorySize = config.memorySize
    configuration.entropyDevices = [VZVirtioEntropyDeviceConfiguration()]

    let disk = try VZDiskImageStorageDeviceAttachment(url: diskURL, readOnly: false)
    configuration.storageDevices = [VZVirtioBlockDeviceConfiguration(attachment: disk)]

    let network = VZVirtioNetworkDeviceConfiguration()
    network.macAddress = VZMACAddress(string: config.macAddress) ?? VZMACAddress.randomLocallyAdministered()
    network.attachment = VZNATNetworkDeviceAttachment()
    configuration.networkDevices = [network]

    configuration.socketDevices = [VZVirtioSocketDeviceConfiguration()]

    // Deliberately no audio devices, no USB accessories.
    if graphics {
      let device = VZMacGraphicsDeviceConfiguration()
      device.displays = [
        VZMacGraphicsDisplayConfiguration(
          widthInPixels: config.display?.width ?? 1024,
          heightInPixels: config.display?.height ?? 768,
          pixelsPerInch: 72)
      ]
      configuration.graphicsDevices = [device]
      configuration.keyboards = [VZMacKeyboardConfiguration()]
      configuration.pointingDevices = [VZMacTrackpadConfiguration()]
    } else {
      configuration.graphicsDevices = []
      configuration.keyboards = []
      configuration.pointingDevices = []
    }

    if let serialLog {
      if !FileManager.default.fileExists(atPath: serialLog.path) {
        FileManager.default.createFile(atPath: serialLog.path, contents: nil)
      }
      let writer = try FileHandle(forWritingTo: serialLog)
      writer.seekToEndOfFile()
      let serial = VZVirtioConsoleDeviceSerialPortConfiguration()
      guard let reader = FileHandle(forReadingAtPath: "/dev/null") else {
        throw RawVZError.invalid("could not open /dev/null for the serial port")
      }
      serial.attachment = VZFileHandleSerialPortAttachment(
        fileHandleForReading: reader, fileHandleForWriting: writer)
      configuration.serialPorts = [serial]
    }

    return configuration
  }

  /// Boots a VM for a fixed watch window, then stops it. With `graphics: false`
  /// there is no graphics device and no input device at all.
  @MainActor
  public static func headlessBoot(
    vmDirectory: URL, graphics: Bool, seconds: Double, serialLog: URL
  ) async throws -> BootResult {
    let configuration = try makeConfiguration(
      vmDirectory: vmDirectory, graphics: graphics, serialLog: serialLog)
    try configuration.validate()

    let diskURL = vmDirectory.appendingPathComponent("disk.img")
    let diskBefore = allocatedBytes(diskURL)
    let started = Monotonic.now()
    let vm = VZVirtualMachine(configuration: configuration, queue: .main)
    try await vm.start()

    var stateAfter = "running"
    var guestIP: String?
    var sshSeconds: Double?
    while Monotonic.now() - started < seconds {
      try await Task.sleep(nanoseconds: 2_000_000_000)
      if vm.state != .running {
        stateAfter = String(describing: vm.state)
        break
      }
      if guestIP == nil {
        guestIP = findGuestIP(mac: try load(vmDirectory).0.macAddress)
      }
      if let ip = guestIP, tcpOpen(ip, port: 22, timeout: 2) {
        sshSeconds = Monotonic.now() - started
        break
      }
    }

    // With SSH up, the guest is in userspace and the WindowServer question can
    // be answered directly instead of inferred from logs.
    var probe = SSHProbe(authenticated: false, windowServerPID: nil, loginwindowPID: nil,
                         guestVersion: "", raw: "")
    if let ip = guestIP, sshSeconds != nil {
      // loginwindow/WindowServer come up after sshd; give the guest time to
      // reach the GUI session before asking.
      let settle = Double(
        ProcessInfo.processInfo.environment["PACA_PROBE_SETTLE"] ?? "") ?? 30
      try await Task.sleep(nanoseconds: UInt64(settle * 1_000_000_000))
      probe = sshProbe(ip)
    }
    if vm.state == .running {
      stateAfter = sshSeconds == nil ? "running-no-ssh" : "running"
      try? await vm.stop()
    }

    let serial = (try? String(contentsOf: serialLog, encoding: .utf8)) ?? ""
    let rss = (try? Host.run(["/bin/ps", "-o", "rss=", "-p", String(getpid())]))
      .flatMap { Double($0.stdout.trimmingCharacters(in: .whitespacesAndNewlines)) } ?? 0
    let logs = inspectGuestLogs(diskURL: diskURL)

    return BootResult(
      variant: graphics ? "graphics-attached" : "no-graphics",
      configurationValid: true,
      started: true,
      stateAfterWatch: stateAfter,
      watchedSeconds: Monotonic.now() - started,
      hostRSSMiB: rss / 1024,
      diskBytesBefore: diskBefore,
      diskBytesAfter: allocatedBytes(diskURL),
      serialBytes: UInt64(serial.utf8.count),
      serialTail: String(serial.suffix(2000)),
      guestIP: guestIP,
      sshOpen: sshSeconds != nil,
      sshSeconds: sshSeconds,
      windowServerPID: probe.windowServerPID,
      loginwindowPID: probe.loginwindowPID,
      guestVersion: probe.guestVersion,
      logWindowServerMentions: logs.windowServerMentions,
      guestLogExcerpt: logs.excerpt
    )
  }

  /// Saves VZ machine state once, then restores it repeatedly. Times the VZ
  /// calls only; guest staleness needs the M1 agent and is answered by probe A's
  /// tart-side measurements for now.
  @MainActor
  public static func stateRestore(
    vmDirectory: URL, bootSeconds: Double, cycles: Int, serialLog: URL, stateURL: URL
  ) async throws -> RestoreResult {
    let configuration = try makeConfiguration(
      vmDirectory: vmDirectory, graphics: true, serialLog: serialLog)
    try configuration.validate()
    var saveRestoreSupported = true
    do { try configuration.validateSaveRestoreSupport() } catch { saveRestoreSupported = false }

    let bootVM = VZVirtualMachine(configuration: configuration, queue: .main)
    try await bootVM.start()
    let bootDeadline = Monotonic.now() + bootSeconds
    while Monotonic.now() < bootDeadline && bootVM.state == .running {
      try await Task.sleep(nanoseconds: 200_000_000)
    }
    let booted = bootVM.state == .running

    var saveSeconds = 0.0
    var snapshotBytes: UInt64 = 0
    if booted {
      try await bootVM.pause()
      try? FileManager.default.removeItem(at: stateURL)
      (_, saveSeconds) = try await Monotonic.measureAsync {
        try await bootVM.saveMachineStateTo(url: stateURL)
      }
      snapshotBytes = allocatedBytes(stateURL)
      try? await bootVM.stop()
    }

    var restores: [Double] = []
    var resumes: [Double] = []
    var failures: [String] = []
    if booted {
      for cycle in 1...max(cycles, 1) {
        do {
          // The restore configuration must match the saved one device for
          // device, including the serial port.
          let fresh = try makeConfiguration(
            vmDirectory: vmDirectory, graphics: true, serialLog: serialLog)
          let vm = VZVirtualMachine(configuration: fresh, queue: .main)
          let (_, restoreSeconds) = try await Monotonic.measureAsync {
            try await vm.restoreMachineStateFrom(url: stateURL)
          }
          let (_, resumeSeconds) = try await Monotonic.measureAsync {
            try await vm.resume()
          }
          restores.append(restoreSeconds)
          resumes.append(resumeSeconds)
          print("raw restore \(cycle): restore \(Format.number(restoreSeconds))s "
            + "resume \(Format.number(resumeSeconds))s")
          try? await vm.stop()
        } catch {
          failures.append("cycle \(cycle): \(error)")
        }
      }
    }

    return RestoreResult(
      variant: "raw-vz-graphics",
      configurationValid: true,
      saveRestoreSupported: saveRestoreSupported,
      booted: booted,
      saveSeconds: saveSeconds,
      snapshotBytes: snapshotBytes,
      restoreSeconds: restores,
      resumeSeconds: resumes,
      failures: failures
    )
  }

  static func allocatedBytes(_ url: URL) -> UInt64 {
    let values = try? url.resourceValues(forKeys: [.totalFileAllocatedSizeKey])
    if let allocated = values?.totalFileAllocatedSize { return UInt64(allocated) }
    let attributes = try? FileManager.default.attributesOfItem(atPath: url.path)
    return (attributes?[.size] as? NSNumber)?.uint64Value ?? 0
  }

  public struct SSHProbe {
    public var authenticated: Bool
    public var windowServerPID: Int?
    public var loginwindowPID: Int?
    public var guestVersion: String
    public var raw: String
  }

  /// Logs into the guest as the image's default admin account and asks whether
  /// WindowServer/loginwindow are running. Probe-only: the M1 agent replaces it.
  public static func sshProbe(_ host: String, password: String? = nil) -> SSHProbe {
    let password = password ?? ProcessInfo.processInfo.environment["PACA_GUEST_PASSWORD"] ?? "admin"
    let script = """
      set timeout 30
      set ip [lindex $argv 0]
      set cmd [lindex $argv 1]
      spawn ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
        -o PreferredAuthentications=password -o PubkeyAuthentication=no admin@$ip $cmd
      expect {
        -re "(P|p)assword:" { send "\(password)\r"; exp_continue }
        -re "(P|p)ermission denied" { puts "PACA_AUTH_FAILED"; exit 2 }
        timeout { puts "PACA_TIMEOUT"; exit 3 }
        eof
      }
      """
    let command = "echo PACA_BEGIN; pgrep -x WindowServer; echo PACA_SEP; "
      + "pgrep -x loginwindow; echo PACA_SEP; sw_vers -productVersion; echo PACA_END"
    let scriptURL = FileManager.default.temporaryDirectory
      .appendingPathComponent("paca-ssh-\(UUID().uuidString).exp")
    defer { try? FileManager.default.removeItem(at: scriptURL) }
    guard (try? script.write(to: scriptURL, atomically: true, encoding: .utf8)) != nil else {
      return SSHProbe(authenticated: false, windowServerPID: nil, loginwindowPID: nil,
                      guestVersion: "", raw: "could not write expect script")
    }
    guard let result = try? Host.run(
      ["/usr/bin/expect", "-f", scriptURL.path, host, command], timeout: 60) else {
      return SSHProbe(authenticated: false, windowServerPID: nil, loginwindowPID: nil,
                      guestVersion: "", raw: "expect failed")
    }
    let text = result.stdout
    // The command line itself is echoed by expect and contains the markers, so
    // the real output is after the last PACA_BEGIN.
    guard let begin = text.range(of: "PACA_BEGIN", options: .backwards),
          let end = text.range(of: "PACA_END", options: .backwards),
          begin.upperBound < end.lowerBound else {
      return SSHProbe(authenticated: false, windowServerPID: nil, loginwindowPID: nil,
                      guestVersion: "", raw: String(text.suffix(500)))
    }
    let body = String(text[begin.upperBound..<end.lowerBound])
    let parts = body.components(separatedBy: "PACA_SEP")
    func pid(_ part: String?) -> Int? {
      guard let part else { return nil }
      let digits = part.trimmingCharacters(in: .whitespacesAndNewlines)
      return Int(digits)
    }
    if body.contains("echo PACA_BEGIN") {
      return SSHProbe(authenticated: false, windowServerPID: nil, loginwindowPID: nil,
                      guestVersion: "", raw: "marker parsing failed")
    }
    let version = parts.count > 2
      ? parts[2].trimmingCharacters(in: .whitespacesAndNewlines).split(separator: "\n").first
        .map(String.init) ?? "" : ""
    return SSHProbe(
      authenticated: true,
      windowServerPID: pid(parts.first),
      loginwindowPID: pid(parts.count > 1 ? parts[1] : nil),
      guestVersion: version,
      raw: String(body.suffix(500)))
  }

  /// Finds the guest's NAT address by MAC using the DHCP lease database, falling
  /// back to the host ARP cache. This is how tart finds `tart ip` too.
  public static func findGuestIP(mac: String) -> String? {
    let wanted = mac.lowercased().replacingOccurrences(of: ":", with: "")
    // The lease database appends, so the last match is the most recent boot.
    if let leases = try? String(contentsOfFile: "/var/db/dhcpd_leases", encoding: .utf8) {
      var found: String?
      for block in leases.components(separatedBy: "}") {
        let fields = block.components(separatedBy: "\n")
        let hw = fields.first { $0.contains("hw_address=") } ?? ""
        let ip = fields.first { $0.contains("ip_address=") } ?? ""
        let hardware = hw.replacingOccurrences(of: ":", with: "")
          .replacingOccurrences(of: " ", with: "").lowercased()
        guard let ipValue = ip.split(separator: "=").last.map(String.init) else { continue }
        if hardware.contains(wanted) { found = ipValue }
      }
      if let found { return found }
    }
    let arp = (try? Host.run(["/usr/sbin/arp", "-an"]))?.stdout ?? ""
    for line in arp.split(separator: "\n") where line.lowercased().contains(mac.lowercased()) {
      if let open = line.firstIndex(of: "("), let close = line.firstIndex(of: ")") {
        return String(line[line.index(after: open)..<close])
      }
    }
    return nil
  }

  public static func tcpOpen(_ host: String, port: Int, timeout: Double = 3) -> Bool {
    let result = try? Host.run(
      ["/usr/bin/nc", "-z", "-G", String(Int(timeout)), host, String(port)],
      timeout: timeout + 2)
    return result?.succeeded ?? false
  }

  /// Mounts the (stopped) guest disk read-only and looks for evidence in the
  /// legacy system log. Unified logging lives in tracev3 stores that cannot be
  /// decoded off-host, so absence of a mention is not evidence of absence.
  public static func inspectGuestLogs(diskURL: URL) -> (windowServerMentions: Int, excerpt: String) {
    let mount = FileManager.default.temporaryDirectory
      .appendingPathComponent("paca-guest-\(UUID().uuidString)", isDirectory: true)
    try? FileManager.default.createDirectory(at: mount, withIntermediateDirectories: true)
    defer {
      _ = try? Host.run(["/usr/bin/hdiutil", "detach", mount.path, "-force"], timeout: 60)
      try? FileManager.default.removeItem(at: mount)
    }

    let attach = try? Host.run(
      ["/usr/bin/hdiutil", "attach", "-readonly", "-noverify", "-noautoopen",
       "-mountpoint", mount.path, diskURL.path],
      timeout: 120)
    guard let attach, attach.succeeded else { return (0, "") }

    let systemLog = mount.appendingPathComponent("var/log/system.log")
    let text = (try? String(contentsOf: systemLog, encoding: .utf8)) ?? ""
    let mentions = text.components(separatedBy: "WindowServer").count - 1
    let excerpt = text.split(separator: "\n")
      .filter { $0.contains("WindowServer") || $0.contains("loginwindow") }
      .suffix(20)
      .joined(separator: "\n")
    return (mentions, String(excerpt.suffix(2000)))
  }
}

extension Monotonic {
  static func measureAsync<T>(_ body: () async throws -> T) async rethrows -> (T, Double) {
    let start = now()
    let value = try await body()
    return (value, now() - start)
  }
}
