import Foundation
import PacaProtocol
import PacaSupport
@preconcurrency import Virtualization

/// Boots one assembled image directory with Virtualization.framework. No tart:
/// the product owns the VZ configuration and lifecycle.
@MainActor
public final class VirtualMachine {
  public let directory: URL
  public let config: GuestConfig
  public let macAddress: String
  public let serialLog: URL?
  public private(set) var stateDescription: String = "not started"

  private let configuration: VZVirtualMachineConfiguration
  private var machine: VZVirtualMachine?

  public init(
    directory: URL,
    macAddress: String? = nil,
    cpuCount: Int? = nil,
    memoryMiB: Int? = nil,
    serialLog: URL? = nil,
    shares: [ShareSpec] = []
  ) throws {
    self.directory = directory
    self.config = try GuestConfig.load(from: directory)
    self.macAddress = macAddress ?? config.macAddress
    self.serialLog = serialLog
    self.configuration = try Self.makeConfiguration(
      directory: directory, config: config, macAddress: self.macAddress,
      cpuCount: cpuCount, memoryMiB: memoryMiB, serialLog: serialLog,
      shares: shares)
    do {
      try configuration.validate()
    } catch {
      throw RuntimeError.vm("invalid VM configuration: \(error)")
    }
  }

  public func start() async throws {
    let machine = VZVirtualMachine(configuration: configuration, queue: .main)
    self.machine = machine
    do {
      if config.isMacOS {
        let options = VZMacOSVirtualMachineStartOptions()
        options.startUpFromMacOSRecovery = false
        try await machine.start(options: options)
      } else {
        try await machine.start()
      }
      stateDescription = "running"
    } catch {
      stateDescription = "failed: \(error)"
      throw RuntimeError.vm("could not start: \(error)")
    }
  }

  public func stop() async {
    guard let machine else { return }
    defer { self.machine = nil }
    guard machine.state == .running || machine.state == .paused else {
      stateDescription = String(describing: machine.state)
      return
    }
    try? await machine.stop()
    stateDescription = "stopped"
  }

  public var isRunning: Bool { machine?.state == .running }

  /// Connects to Paca's guest agent. VZ gives the host a file descriptor for the
  /// guest's listening vsock port; the connection is retried until the agent is
  /// up or the timeout expires.
  public func connectToAgent(
    port: UInt32 = pacaAgentDefaultPort, timeout: Double = 60
  ) async throws -> GuestAgentClient {
    let deadline = Date().addingTimeInterval(timeout)
    var lastError: Error?
    while Date() < deadline {
      guard let machine, let device = machine.socketDevices.first as? VZVirtioSocketDevice else {
        throw RuntimeError.vm("virtual machine has no vsock device")
      }
      do {
        let connection: VZVirtioSocketConnection = try await withCheckedThrowingContinuation {
          (continuation: CheckedContinuation<VZVirtioSocketConnection, Error>) in
          device.connect(toPort: port) { result in
            switch result {
            case .success(let connection):
              continuation.resume(returning: connection)
            case .failure(let error):
              continuation.resume(throwing: error)
            }
          }
        }
        let remaining = max(1, deadline.timeIntervalSinceNow)
        return try await GuestAgentClient.connect(
          connection: connection, timeout: min(10, remaining))
      } catch {
        lastError = error
        try? await Task.sleep(nanoseconds: 300_000_000)
      }
    }
    throw RuntimeError.network(
      "guest agent did not answer on vsock port \(port): "
        + (lastError.map { "\($0)" } ?? "no connection"))
  }
  public var currentState: String {
    machine.map { String(describing: $0.state) } ?? stateDescription
  }

  static func makeConfiguration(
    directory: URL, config: GuestConfig, macAddress: String,
    cpuCount: Int?, memoryMiB: Int?, serialLog: URL?, shares: [ShareSpec] = []
  ) throws -> VZVirtualMachineConfiguration {
    let nvramURL = directory.appendingPathComponent("nvram.bin")
    let diskURL = directory.appendingPathComponent("disk.img")
    guard FileManager.default.fileExists(atPath: diskURL.path) else {
      throw RuntimeError.image("missing \(diskURL.path)")
    }
    guard FileManager.default.fileExists(atPath: nvramURL.path) else {
      throw RuntimeError.image("missing \(nvramURL.path)")
    }

    let configuration = VZVirtualMachineConfiguration()

    if config.isMacOS {
      guard let ecidData = Data(base64Encoded: config.ecid ?? ""),
            let ecid = VZMacMachineIdentifier(dataRepresentation: ecidData) else {
        throw RuntimeError.config("invalid or missing ecid")
      }
      guard let hardwareData = Data(base64Encoded: config.hardwareModel ?? ""),
            let hardwareModel = VZMacHardwareModel(dataRepresentation: hardwareData) else {
        throw RuntimeError.config("invalid or missing hardwareModel")
      }
      guard hardwareModel.isSupported else {
        throw RuntimeError.config("hardwareModel is not supported by this host")
      }
      let platform = VZMacPlatformConfiguration()
      platform.machineIdentifier = ecid
      platform.hardwareModel = hardwareModel
      platform.auxiliaryStorage = VZMacAuxiliaryStorage(url: nvramURL)
      configuration.platform = platform
      configuration.bootLoader = VZMacOSBootLoader()
    } else {
      let platform = VZGenericPlatformConfiguration()
      if let text = config.machineIdentifier,
         let data = Data(base64Encoded: text),
         let identifier = VZGenericMachineIdentifier(dataRepresentation: data) {
        platform.machineIdentifier = identifier
      } else {
        platform.machineIdentifier = VZGenericMachineIdentifier()
      }
      let bootLoader = VZEFIBootLoader()
      bootLoader.variableStore = VZEFIVariableStore(url: nvramURL)
      configuration.platform = platform
      configuration.bootLoader = bootLoader
    }

    configuration.cpuCount = max(cpuCount ?? config.cpuCount, 1)
    let memory = UInt64(memoryMiB ?? Int(config.memorySize / 1_048_576))
    configuration.memorySize = max(memory, 512) * 1_048_576
    configuration.entropyDevices = [VZVirtioEntropyDeviceConfiguration()]

    let disk = try VZDiskImageStorageDeviceAttachment(url: diskURL, readOnly: false)
    configuration.storageDevices = [VZVirtioBlockDeviceConfiguration(attachment: disk)]

    guard let mac = VZMACAddress(string: macAddress) else {
      throw RuntimeError.config("invalid MAC address \(macAddress)")
    }
    let network = VZVirtioNetworkDeviceConfiguration()
    network.macAddress = mac
    network.attachment = VZNATNetworkDeviceAttachment()
    configuration.networkDevices = [network]

    if !shares.isEmpty {
      configuration.directorySharingDevices = shares.map { spec in
        let directory = VZSharedDirectory(
          url: URL(fileURLWithPath: spec.hostPath), readOnly: spec.readOnly)
        let device = VZVirtioFileSystemDeviceConfiguration(tag: spec.tag)
        device.share = VZSingleDirectoryShare(directory: directory)
        return device
      }
    }

    // Reserved for the guest agent.
    configuration.socketDevices = [VZVirtioSocketDeviceConfiguration()]

    // Deliberately headless: no display, no audio, no input devices.
    configuration.graphicsDevices = []
    configuration.audioDevices = []
    configuration.keyboards = []
    configuration.pointingDevices = []

    if let serialLog {
      if !FileManager.default.fileExists(atPath: serialLog.path) {
        FileManager.default.createFile(atPath: serialLog.path, contents: nil)
      }
      let writer = try FileHandle(forWritingTo: serialLog)
      writer.seekToEndOfFile()
      guard let reader = FileHandle(forReadingAtPath: "/dev/null") else {
        throw RuntimeError.vm("could not open /dev/null for the serial port")
      }
      let serial = VZVirtioConsoleDeviceSerialPortConfiguration()
      serial.attachment = VZFileHandleSerialPortAttachment(
        fileHandleForReading: reader, fileHandleForWriting: writer)
      configuration.serialPorts = [serial]
    }

    return configuration
  }
}
