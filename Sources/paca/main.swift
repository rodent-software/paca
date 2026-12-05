import Foundation
import PacaBench
import PacaSupport
import PacaOCI
import PacaProtocol
import PacaRuntime

@main
struct PacaMain {
  @MainActor
  static func main() async {
    signal(SIGPIPE, SIG_IGN)
    do {
      try await run()
    } catch {
      FileHandle.standardError.write(Data("paca: \(error)\n".utf8))
      exit(1)
    }
  }

  @MainActor
  static func run() async throws {
    let arguments = Arguments(Array(CommandLine.arguments.dropFirst()))

    if arguments.flag("version") {
      print(Arguments.version)
      return
    }

    guard let area = arguments.next() else {
      print(usage)
      return
    }

    if area == "help" || area == "--help" || area == "-h" {
      print(usage)
      return
    }

    if area == "version" || area == "--version" || area == "-v" {
      print(Arguments.version)
      return
    }

    if area == "__vmhost" {
      let runDirectory = try arguments.required("run-dir")
      try await VMHost.serve(
        runDirectory: URL(fileURLWithPath: runDirectory, isDirectory: true),
        bootTimeout: arguments.double("boot-timeout") ?? 180)
      return
    }

    if area == "image" {
      try await imageCommand(arguments)
      return
    }

    if area == "run" {
      try await runCommand(arguments)
      return
    }

    if ["create", "ps", "list", "exec", "stop", "rm", "gc", "cp", "ip",
        "start", "state", "kill", "delete"].contains(area) {
      try await sessionCommand(area, arguments)
      return
    }

    guard area == "bench" else {
      throw HostError.invalid("unknown command \(area); see `paca help`")
    }

    guard let command = arguments.next() else {
      print(usage)
      return
    }

    if command == "help" || command == "--help" || command == "-h" {
      print(usage)
      return
    }

    if command == "machine" {
      let encoder = JSONEncoder()
      encoder.outputFormatting = [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]
      print(String(data: try encoder.encode(Machine.current()), encoding: .utf8) ?? "")
      return
    }

    if command == "version" {
      print("paca \(Machine.current().harnessRevision) (tart \(Tart.version()))")
      return
    }

    // Validates recorder/CSV plumbing without touching a VM. Used by CI and when
    // the harness itself changes.
    if command == "selftest" {
      let recorder = try Recorder(guestImage: "selftest")
      recorder.record(
        metric: "SELFTEST", driver: "none", workload: "synthetic",
        samples: (1...20).map { Double($0) / 10 }, unit: "s", note: "plumbing only")
      recorder.recordSingle(
        metric: "SELFTEST.single", driver: "none", value: 0.5, unit: "s")
      try recorder.flush()
      let csv = try String(
        contentsOf: recorder.directory.appendingPathComponent("results.csv"), encoding: .utf8)
      guard csv.contains("SELFTEST"), csv.contains("1.050") else {
        throw HostError.invalid("selftest: unexpected CSV:\n\(csv)")
      }
      try FileManager.default.removeItem(at: recorder.directory)
      print("selftest ok")
      return
    }

    switch command {
    case "e1", "e2", "e3", "e4", "e5", "all", "probe-a", "probe-b", "probe-cap":
      let base = try arguments.required("base")
      let options = try benchOptions(arguments, base: base)
      let recorder = try Recorder(
        runID: arguments.string("run-id"), guestImage: base)
      print("run \(recorder.runID) -> \(recorder.directory.path)")

      switch command {
      case "e1": try Bench.e1(recorder, options)
      case "e2": try Bench.e2(recorder, options)
      case "e3": try Bench.e3(recorder, options)
      case "e4": try Bench.e4(recorder, options)
      case "e5": try Bench.e5(recorder, options)
      case "probe-a": try Probes.stateRestore(recorder, options)
      case "probe-b": try Probes.headless(recorder, options)
      case "probe-cap": try Probes.macosCap(recorder, options)
      default:
        try Bench.e1(recorder, options)
        try Bench.e2(recorder, options)
        try Bench.e4(recorder, options)
        if options.fixture != nil { try Bench.e5(recorder, options) }
        if !options.densityLevels.isEmpty { try Bench.e3(recorder, options) }
      }

      try recorder.flush()
      print("\n" + recorder.table())
      print("wrote \(recorder.directory.path)")

    case "ssh-probe":
      let host = try arguments.required("host")
      let probe = RawVZ.sshProbe(host)
      print("authenticated=\(probe.authenticated) windowserver=\(probe.windowServerPID.map(String.init) ?? "none") "
        + "loginwindow=\(probe.loginwindowPID.map(String.init) ?? "none") guest=\(probe.guestVersion)")
      print(probe.raw)

    case "raw-headless":
      let vm = try arguments.required("vm")
      let seconds = arguments.double("seconds") ?? 180
      let graphics = arguments.flag("graphics")
      let recorder = try Recorder(
        runID: arguments.string("run-id"), guestImage: vm)
      let log = recorder.rawDirectory.appendingPathComponent(
        "raw-headless-\(graphics ? "graphics" : "nographics").log")
      let result = try await RawVZ.headlessBoot(
        vmDirectory: Tart.vmDirectory(vm), graphics: graphics, seconds: seconds, serialLog: log)
      recorder.recordSingle(
        metric: "PROBE_B.raw_boot", driver: "raw-vz",
        workload: result.variant, value: result.watchedSeconds, unit: "s",
        note: "state after watch: \(result.stateAfterWatch); disk \(result.diskBytesBefore) -> "
          + "\(result.diskBytesAfter) bytes; serial \(result.serialBytes) bytes")
      recorder.recordSingle(
        metric: "PROBE_B.raw_host_rss", driver: "raw-vz", workload: result.variant,
        value: result.hostRSSMiB, unit: "MiB",
        note: "probe process RSS only: VZ guest RAM is not attributed to the process, "
          + "so this is not E2")
      recorder.recordSingle(
        metric: "PROBE_B.raw_ssh", driver: "raw-vz", workload: result.variant,
        value: result.sshOpen ? 1 : 0, unit: "bool",
        note: "password login succeeded on \(result.guestIP ?? "unknown guest IP")")
      if let sshSeconds = result.sshSeconds {
        recorder.recordSingle(
          metric: "PROBE_B.raw_ssh_ready", driver: "raw-vz", workload: result.variant,
          value: sshSeconds, unit: "s",
          note: "from VZ start to a successful SSH login; guest \(result.guestVersion)")
      }
      recorder.recordSingle(
        metric: "PROBE_B.raw_windowserver", driver: "raw-vz", workload: result.variant,
        value: result.windowServerPID == nil ? 0 : 1, unit: "bool",
        note: "pgrep over SSH; pid=\(result.windowServerPID.map(String.init) ?? "none")")
      recorder.recordSingle(
        metric: "PROBE_B.raw_loginwindow", driver: "raw-vz", workload: result.variant,
        value: result.loginwindowPID == nil ? 0 : 1, unit: "bool",
        note: "pgrep over SSH; pid=\(result.loginwindowPID.map(String.init) ?? "none")")
      recorder.recordSingle(
        metric: "PROBE_B.raw_windowserver_log", driver: "raw-vz", workload: result.variant,
        value: Double(result.logWindowServerMentions), unit: "count",
        note: "WindowServer mentions in /var/log/system.log after a forced stop; "
          + "unified log not readable off-host")
      if !result.serialTail.isEmpty {
        recorder.note("raw-headless serial tail: \(result.serialTail.prefix(500))")
      }
      if !result.guestLogExcerpt.isEmpty {
        recorder.note("raw-headless guest log excerpt: \(result.guestLogExcerpt.prefix(500))")
      }
      try recorder.flush()
      print(recorder.table())

    case "raw-restore":
      let vm = try arguments.required("vm")
      let bootSeconds = arguments.double("boot-seconds") ?? 120
      let cycles = arguments.int("cycles") ?? 5
      let recorder = try Recorder(
        runID: arguments.string("run-id"), guestImage: vm)
      let stateURL = recorder.rawDirectory.appendingPathComponent("state.vzvmsave")
      let log = recorder.rawDirectory.appendingPathComponent("raw-restore-boot.log")
      let result = try await RawVZ.stateRestore(
        vmDirectory: Tart.vmDirectory(vm), bootSeconds: bootSeconds, cycles: cycles,
        serialLog: log, stateURL: stateURL)
      recorder.recordSingle(
        metric: "PROBE_A.raw_supported", driver: "raw-vz", workload: result.variant,
        value: result.saveRestoreSupported ? 1 : 0, unit: "bool",
        note: "configuration.validateSaveRestoreSupport()")
      if result.saveSeconds > 0 {
        recorder.recordSingle(
          metric: "PROBE_A.raw_save", driver: "raw-vz", workload: result.variant,
          value: result.saveSeconds, unit: "s")
        recorder.recordSingle(
          metric: "PROBE_A.raw_state_bytes", driver: "raw-vz", workload: result.variant,
          value: Double(result.snapshotBytes), unit: "B")
      }
      recorder.record(
        metric: "PROBE_A.raw_restore", driver: "raw-vz", workload: result.variant,
        samples: result.restoreSeconds, unit: "s",
        note: "restoreMachineStateFrom call only; guest readiness not observable until M1 agent")
      recorder.record(
        metric: "PROBE_A.raw_resume", driver: "raw-vz", workload: result.variant,
        samples: result.resumeSeconds, unit: "s",
        note: "VZ resume() call only")
      for failure in result.failures { recorder.note("raw restore \(failure)") }
      try recorder.flush()
      print(recorder.table())

    default:
      throw HostError.invalid("unknown bench command \(command); see `paca bench help`")
    }
  }

  static func benchOptions(_ arguments: Arguments, base: String) throws -> BenchOptions {
    let density = arguments.string("density").map { value in
      value.split(separator: ",").compactMap { Int($0.trimmingCharacters(in: .whitespaces)) }
    }
    return BenchOptions(
      base: base,
      samples: arguments.int("samples") ?? 20,
      warmup: arguments.int("warmup") ?? 1,
      guestMemoryMB: arguments.int("memory"),
      guestCPU: arguments.int("cpu"),
      densityLevels: density ?? [4],
      fixture: arguments.string("fixture").map { URL(fileURLWithPath: $0) }
    )
  }

  @MainActor
  static func imageCommand(_ arguments: Arguments) async throws {
    guard let subcommand = arguments.next() else {
      print(imageUsage)
      return
    }

    let homeOverride = arguments.string("home").map { URL(fileURLWithPath: $0, isDirectory: true) }
    let home = homeOverride ?? PacaHome.root
    let storeRoot = arguments.string("store").map { URL(fileURLWithPath: $0) }
      ?? home.appendingPathComponent("store", isDirectory: true)

    switch subcommand {
    case "help", "--help", "-h":
      print(imageUsage)

    case "resolve":
      guard let text = arguments.next() else {
        throw HostError.invalid("usage: paca image resolve <reference>")
      }
      let reference = try Reference.parse(text)
      let store = try ContentStore(root: storeRoot)
      print("reference  \(reference)")
      print("registry   \(reference.apiHost)")
      let credentials = try registryCredentials(arguments, registry: reference.registry)
      let resolved = try await RegistryClient(
        reference: reference, credentials: credentials).resolve()
      if let indexDigest = resolved.indexDigest {
        print("index      \(indexDigest)")
      }
      if let platform = resolved.platform {
        print("platform   \(platform)")
      }
      print("manifest   \(resolved.digest) (\(resolved.mediaType), "
        + "\(resolved.manifestBytes.count) bytes)")
      if let config = resolved.manifest.config {
        print("config     \(config.digest) (\(config.mediaType), \(config.size) bytes)")
      }
      for (index, layer) in (resolved.manifest.layers ?? []).enumerated() {
        print("layer \(index)    \(layer.digest) (\(layer.mediaType), \(layer.size) bytes)")
      }
      _ = try store.put(resolved.manifestBytes)

    case "prepare":
      guard let name = arguments.next() else {
        throw HostError.invalid("usage: paca image prepare <image> [--agent <path>]")
      }
      let password = arguments.string("password")
        ?? ProcessInfo.processInfo.environment["PACA_GUEST_PASSWORD"]
        ?? "admin"
      let agentBinary = arguments.string("agent").map { URL(fileURLWithPath: $0) }
        ?? defaultAgentBinary()
      let port = UInt32(arguments.int("port") ?? Int(pacaAgentDefaultPort))
      let marker = try await ImagePreparation.prepare(
        image: name,
        home: home,
        password: password,
        agentBinary: agentBinary,
        port: port,
        timeout: arguments.double("timeout") ?? 900,
        keep: arguments.flag("keep"),
        force: arguments.flag("force"))
      print("prepared  \(name)")
      print("agent     \(marker.agentPath) (protocol v\(marker.protocolVersion), "
        + "vsock port \(marker.port), user \(marker.user))")
      print("installed \(marker.installedAt)")

    case "pull":
      guard let text = arguments.next() else {
        throw HostError.invalid("usage: paca image pull <reference> [--name <name>]")
      }
      let reference = try Reference.parse(text)
      let store = try ContentStore(root: storeRoot)
      let credentials = try registryCredentials(arguments, registry: reference.registry)
      let client = RegistryClient(reference: reference, credentials: credentials)
      let name = arguments.string("name") ?? ImageNaming.defaultName(for: reference)
      let vms = home.appendingPathComponent("vms", isDirectory: true)
      try FileManager.default.createDirectory(at: vms, withIntermediateDirectories: true)
      let storeLock = try FileLock(
        path: store.root.appendingPathComponent(".lock").path, shared: true)
      defer { storeLock.close() }
      let lock = try FileLock(path: vms.appendingPathComponent(".\(name).lock").path)
      defer { lock.close() }
      print("resolving \(reference)")
      let resolved = try await client.resolve()
      print("manifest  \(resolved.digest)")
      let directory = vms.appendingPathComponent(name, isDirectory: true)
      let blobs = CachingBlobSource(store: store, remote: client)
      let assembler = ImageAssembler(blobs: blobs)
      let result = try await assembler.assemble(
        resolved: resolved, name: name, into: directory, force: arguments.flag("force"))
      print("pulled    \(result.reference)")
      print("image     \(result.name) -> \(result.directory)")
      print("disk      \(result.uncompressedDiskBytes) bytes in \(result.chunkCount) chunks")
      print("nvram     \(result.nvramBytes) bytes")

    case "unpack":
      guard let text = arguments.next() else {
        throw HostError.invalid("usage: paca image unpack <reference> [--name <name>]")
      }
      let reference = try Reference.parse(text)
      let platformText = arguments.string("platform") ?? "linux/arm64"
      guard let platform = Platform(parsing: platformText) else {
        throw HostError.invalid(
          "--platform expects os/architecture[/variant], got '\(platformText)'")
      }
      let name = arguments.string("name") ?? ImageNaming.defaultName(for: reference)
      let rootfsParent = home.appendingPathComponent("rootfs", isDirectory: true)
      try FileManager.default.createDirectory(
        at: rootfsParent, withIntermediateDirectories: true)
      let directory = rootfsParent.appendingPathComponent(name, isDirectory: true)
      let lock = try FileLock(
        path: rootfsParent.appendingPathComponent(".\(name).lock").path)
      defer { lock.close() }
      let store = try ContentStore(root: storeRoot)
      let storeLock = try FileLock(
        path: store.root.appendingPathComponent(".lock").path, shared: true)
      defer { storeLock.close() }
      let credentials = try registryCredentials(arguments, registry: reference.registry)
      let remote = RegistryClient(reference: reference, credentials: credentials)
      print("resolving \(reference) (\(platform))")
      let resolved = try await remote.resolve(platform: platform)
      print("manifest  \(resolved.digest)")
      let result = try await ImageUnpacker.unpack(
        resolved: resolved, name: name, into: directory, remote: remote,
        store: store, force: arguments.flag("force")) { message in
          if ProcessInfo.processInfo.environment["PACA_DEBUG"] != nil {
            FileHandle.standardError.write(Data((message + "\n").utf8))
          }
        }
      let metaURL = rootfsParent.appendingPathComponent("\(name).json")
      let encoder = JSONEncoder()
      encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
      try encoder.encode(result).write(to: metaURL)
      print("unpacked  \(result.reference)@\(result.digest)")
      print("rootfs    \(result.directory)")
      print("platform  \(result.platform), \(result.layers.count) layers, \(result.bytes) bytes")

    case "store":
      let store = try ContentStore(root: storeRoot)
      let digests = try store.allDigests()
      print("store    \(store.root.path)")
      print("blobs    \(digests.count)")
      print("bytes    \(try store.totalBytes())")
      for digest in digests.prefix(20) {
        let size = (try store.data(digest, verify: false)?.count) ?? 0
        print("  \(digest)  \(size) bytes")
      }

    case "list":
      let vms = home.appendingPathComponent("vms", isDirectory: true)
      let entries = (try? FileManager.default.contentsOfDirectory(
        at: vms, includingPropertiesForKeys: nil)) ?? []
      var found = 0
      for entry in entries.sorted(by: { $0.lastPathComponent < $1.lastPathComponent }) {
        let source = entry.appendingPathComponent("source.json")
        guard let data = try? Data(contentsOf: source),
              let image = try? JSONDecoder().decode(AssembledImage.self, from: data) else {
          continue
        }
        found += 1
        print("\(image.name)\t\(image.reference)@\(image.digest.prefix(19))\t"
          + "\(image.uncompressedDiskBytes) bytes\t\(image.assembledAt)")
      }
      if found == 0 {
        print("no images in \(vms.path)")
      }

    case "rm":
      guard let name = arguments.next() else {
        throw HostError.invalid("usage: paca image rm <image>")
      }
      let vms = home.appendingPathComponent("vms", isDirectory: true)
      let directory = vms.appendingPathComponent(name, isDirectory: true)
      var isDirectory: ObjCBool = false
      guard FileManager.default.fileExists(atPath: directory.path, isDirectory: &isDirectory),
            isDirectory.boolValue else {
        throw RuntimeError.image("no local image '\(name)'")
      }
      let lock = try FileLock(path: vms.appendingPathComponent(".\(name).lock").path)
      defer { lock.close() }
      try FileManager.default.removeItem(at: directory)
      print("removed image \(name) (blobs kept; run `paca image prune`)")

    case "prune":
      let store = try ContentStore(root: storeRoot)
      let lock = try FileLock(path: store.root.appendingPathComponent(".lock").path)
      defer { lock.close() }
      let referenced = LocalImages.referencedDigests(home: home)
      let dryRun = arguments.flag("dry-run")
      var removed = 0
      var bytes: UInt64 = 0
      for digest in try store.allDigests() where !referenced.contains(digest) {
        let path = store.path(for: digest)
        let size = (try? path.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0
        if dryRun {
          print("would remove \(digest) (\(size) bytes)")
        } else {
          try? FileManager.default.removeItem(at: path)
          print("removed \(digest) (\(size) bytes)")
        }
        removed += 1
        bytes += UInt64(size)
      }
      print("\(dryRun ? "would remove" : "removed") \(removed) unreferenced blobs, "
        + "\(bytes) bytes; \(referenced.count) referenced digests")

    case "push":
      guard let name = arguments.next() else {
        throw HostError.invalid("usage: paca image push <image> [--to <reference>]")
      }
      let vms = home.appendingPathComponent("vms", isDirectory: true)
      let directory = vms.appendingPathComponent(name, isDirectory: true)
      guard let sourceData = try? Data(contentsOf: directory.appendingPathComponent("source.json")),
            let source = try? JSONDecoder().decode(AssembledImage.self, from: sourceData) else {
        throw RuntimeError.image(
          "\(name) has no source.json (pull it first, or it was imported without a manifest)")
      }
      let manifestBytes = try Data(contentsOf: directory.appendingPathComponent("manifest.json"))
      let manifestDigest = Digest.sha256(manifestBytes)
      guard manifestDigest.string == source.digest else {
        throw RuntimeError.image(
          "manifest.json does not match source.json (\(manifestDigest) vs \(source.digest))")
      }
      let manifest = try JSONDecoder().decode(ImageManifest.self, from: manifestBytes)
      let target: Reference
      if let to = arguments.string("to") {
        target = try Reference.parse(to)
      } else {
        guard var original = try? Reference.parse(source.reference) else {
          throw HostError.invalid("--to is required (source reference is unparseable)")
        }
        if original.tag == nil && original.digest == nil { original.tag = "latest" }
        target = original
      }
      let referenceName = target.digest?.string ?? target.tag ?? "latest"
      let credentials = try registryCredentials(arguments, registry: target.registry)
      let remote = RegistryClient(reference: target, credentials: credentials)
      let sourceReference = try? Reference.parse(source.reference)
      let sourceCredentials = try sourceReference.map {
        try registryCredentials(arguments, registry: $0.registry)
      } ?? nil
      var hydrate: (@Sendable (Digest, Int) async throws -> Data)?
      if let sourceReference {
        hydrate = { digest, size in
          try await RegistryClient(
            reference: sourceReference, credentials: sourceCredentials)
            .fetchBlob(digest, expectedSize: size > 0 ? size : nil)
        }
      }
      let store = try ContentStore(root: storeRoot)
      let storeLock = try FileLock(
        path: store.root.appendingPathComponent(".lock").path, shared: true)
      defer { storeLock.close() }
      print("pushing   \(name) -> \(target)")
      let outcome = try await ImagePusher.push(
        manifestBytes: manifestBytes, manifest: manifest, target: target,
        referenceName: referenceName, store: store, remote: remote,
        hydrate: hydrate) { message in
          if ProcessInfo.processInfo.environment["PACA_DEBUG"] != nil {
            FileHandle.standardError.write(Data((message + "\n").utf8))
          }
        }
      print("pushed    \(target)@\(outcome.digest)")
      print("blobs     \(outcome.uploaded) uploaded, \(outcome.skipped) already present, "
        + "\(outcome.bytes) chunk bytes")

    case "inspect":
      guard let text = arguments.next() else {
        throw HostError.invalid("usage: paca image inspect <image|reference> [--remote]")
      }
      if arguments.flag("remote") {
        let reference = try Reference.parse(text)
        let credentials = try registryCredentials(arguments, registry: reference.registry)
        let resolved = try await RegistryClient(
          reference: reference, credentials: credentials).resolve()
        print("reference  \(resolved.reference)")
        if let index = resolved.indexDigest { print("index      \(index)") }
        if let platform = resolved.platform { print("platform   \(platform)") }
        print("manifest   \(resolved.digest) (\(resolved.mediaType))")
        if let config = resolved.manifest.config {
          print("config     \(config.digest) (\(config.mediaType), \(config.size) bytes)")
        }
        for (index, layer) in (resolved.manifest.layers ?? []).enumerated() {
          print("layer \(index)    \(layer.digest) (\(layer.mediaType), \(layer.size) bytes)")
        }
        return
      }
      let directory = home.appendingPathComponent("vms", isDirectory: true)
        .appendingPathComponent(text, isDirectory: true)
      guard let sourceData = try? Data(contentsOf: directory.appendingPathComponent("source.json")),
            let source = try? JSONDecoder().decode(AssembledImage.self, from: sourceData) else {
        throw RuntimeError.image("no local image '\(text)' (see `paca image list`)")
      }
      let manifestBytes = try Data(contentsOf: directory.appendingPathComponent("manifest.json"))
      let manifest = try JSONDecoder().decode(ImageManifest.self, from: manifestBytes)
      let prepared = ImagePreparation.marker(in: directory) != nil
      print("image      \(source.name)")
      print("reference  \(source.reference)")
      print("digest     \(source.digest)")
      print("mediaType  \(manifest.mediaType ?? "-")")
      print("config     \(manifest.config?.digest ?? "-") "
        + "(\(manifest.config?.mediaType ?? "-"))")
      print("layers     \(manifest.layers?.count ?? 0)")
      print("disk       \(source.uncompressedDiskBytes) bytes in \(source.chunkCount) chunks")
      print("nvram      \(source.nvramBytes) bytes")
      print("agent      \(prepared ? "prepared" : "not prepared")")
      print("assembled  \(source.assembledAt)")

    default:
      throw HostError.invalid("unknown image command \(subcommand); see `paca image help`")
    }
  }

  @MainActor
  static func sessionCommand(_ subcommand: String, _ arguments: Arguments) async throws {
    let home = arguments.string("home").map { URL(fileURLWithPath: $0, isDirectory: true) }
      ?? PacaHome.root
    // runc-style --root only relocates container state; images stay in home.
    let runsRoot = arguments.string("root").map {
      URL(fileURLWithPath: $0, isDirectory: true)
    }

    switch subcommand {
    case "create":
      if let bundlePath = arguments.string("bundle") {
        guard let id = arguments.next() else {
          throw HostError.invalid("usage: paca create --bundle <dir> <id>")
        }
        guard RunState.isValidName(id) else {
          throw HostError.invalid("invalid container id '\(id)'")
        }
        let bundle = try OCIContract.loadBundle(bundlePath)
        guard arguments.list("publish").isEmpty else {
          throw HostError.invalid("--publish is not supported with --bundle")
        }
        guard let image = arguments.string("image")
          ?? bundle.config.annotations?[OCIContract.imageAnnotation] else {
          throw HostError.invalid(
            "no base image: pass --image or set the '\(OCIContract.imageAnnotation)' annotation")
        }
        var extraShares: [ShareSpec] = []
        for (index, raw) in arguments.list("share").enumerated() {
          let share = try ShareSpec.parse(raw, index: index)
          guard share.tag != OCIContract.rootfsTag else {
            throw HostError.invalid("share tag '\(OCIContract.rootfsTag)' is reserved")
          }
          extraShares.append(share)
        }
        let state = try await SessionCreate.create(
          image: image, name: id, home: home,
          bootTimeout: arguments.double("boot-timeout") ?? 180,
          password: arguments.string("password")
            ?? ProcessInfo.processInfo.environment["PACA_GUEST_PASSWORD"] ?? "admin",
          shares: [OCIContract.rootfsShare(bundle)] + extraShares,
          runsRoot: runsRoot)
        try RunState.update(at: state.directoryURL) {
          $0.bundle = bundle.directory.path
          $0.processArgs = bundle.config.process?.args
          $0.processEnv = bundle.config.process?.env
          $0.processCwd = bundle.config.process?.cwd
          $0.processTerminal = bundle.config.process?.terminal
          $0.processUser = bundle.config.process?.user?.uid.flatMap {
            $0 == 0 ? nil : String($0)
          }
          $0.rootfsGuestPath = OCIContract.rootfsMountPoint
          $0.rootfsHostPath = bundle.rootfs.path
          $0.annotations = bundle.config.annotations
          $0.mainStarted = false
        }
        if let pidFile = arguments.string("pid-file") {
          try "\(state.pid)\n".write(
            toFile: pidFile, atomically: true, encoding: .utf8)
        }
        print("created \(id) (bundle \(bundle.directory.path))")
        return
      }
      guard let image = arguments.next() else {
        throw HostError.invalid("usage: paca create <image> [--name <name>]")
      }
      let publish = arguments.list("publish")
      for mapping in publish {
        let parts = mapping.split(separator: ":", omittingEmptySubsequences: false)
        guard parts.count == 2, let hostPort = UInt16(parts[0]),
              let guestPort = UInt16(parts[1]), hostPort > 0, guestPort > 0 else {
          throw HostError.invalid(
            "invalid --publish '\(mapping)' (expected <host-port>:<guest-port>)")
        }
      }
      var shares: [ShareSpec] = []
      var tags: Set<String> = []
      for (index, raw) in arguments.list("share").enumerated() {
        let share = try ShareSpec.parse(raw, index: index)
        guard tags.insert(share.tag).inserted else {
          throw HostError.invalid("duplicate share tag '\(share.tag)'")
        }
        shares.append(share)
      }
      let state = try await SessionCreate.create(
        image: image,
        name: arguments.string("name"),
        home: home,
        bootTimeout: arguments.double("boot-timeout") ?? 180,
        password: arguments.string("password")
          ?? ProcessInfo.processInfo.environment["PACA_GUEST_PASSWORD"] ?? "admin",
        publish: publish,
        shares: shares,
        runsRoot: runsRoot)
      print("created \(state.name) (pid \(state.pid), image \(state.image))")
      for share in state.shares ?? [] {
        let mode = share.readOnly ? " (read-only)" : ""
        print("share   \(share.tag)\(mode) \(share.hostPath) -> \(share.mountPoint)")
      }
      print("exec    paca exec \(state.name) -- <command>")

    case "ps", "list":
      // runc-compatible: `ps <id>` lists guest processes; bare `ps`/`list`
      // lists containers.
      if subcommand == "ps", let name = arguments.next() {
        let state = try RunState.find(name: name, home: home, root: runsRoot)
        guard state.isAlive else {
          throw RuntimeError.vm("run '\(name)' is not running; `paca list`")
        }
        let client = try ControlClient.connect(
          runDirectory: state.directoryURL, timeout: 10)
        defer { client.close() }
        var output = Data()
        let status = try client.exec(
          command: ["/bin/ps", "-axo", "pid=,ppid=,user=,command="],
          cwd: nil, environment: nil, timeout: 60, user: nil,
          onStdout: { output.append($0) },
          onStderr: { FileHandle.standardError.write($0) })
        struct ProcessEntry: Codable {
          var pid: Int
          var ppid: Int
          var user: String
          var command: String
        }
        var processes: [ProcessEntry] = []
        for line in String(decoding: output, as: UTF8.self).split(separator: "\n") {
          let fields = line.split(
            separator: " ", maxSplits: 3, omittingEmptySubsequences: true)
          guard fields.count == 4, let pid = Int(fields[0]),
                let ppid = Int(fields[1]) else { continue }
          processes.append(ProcessEntry(
            pid: pid, ppid: ppid, user: String(fields[2]),
            command: String(fields[3]).trimmingCharacters(in: .whitespaces)))
        }
        if arguments.string("format") == "json" {
          let encoder = JSONEncoder()
          encoder.outputFormatting = [.sortedKeys]
          FileHandle.standardOutput.write(try encoder.encode(processes))
          FileHandle.standardOutput.write(Data("\n".utf8))
        } else {
          print("PID\tPPID\tUSER\tCOMMAND")
          for process in processes {
            print("\(process.pid)\t\(process.ppid)\t\(process.user)\t\(process.command)")
          }
        }
        exit(status)
      }
      let runs = try RunState.list(home: home, root: runsRoot)
      if arguments.string("format") == "json" {
        struct Entry: Codable {
          var id: String
          var pid: Int32
          var status: String
          var bundle: String?
          var created: String
        }
        let entries = runs.map { (_, state) -> Entry in
          let status: String
          if !state.isAlive {
            status = "stopped"
          } else if state.mainStarted == nil {
            status = "running"
          } else {
            status = OCIContract.status(state)
          }
          return Entry(
            id: state.name, pid: state.isAlive ? state.pid : 0,
            status: status, bundle: state.bundle, created: state.createdAt)
        }
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        FileHandle.standardOutput.write(try encoder.encode(entries))
        FileHandle.standardOutput.write(Data("\n".utf8))
        return
      }
      if runs.isEmpty && subcommand == "ps" {
        print("no runs")
        return
      }
      if subcommand == "list" {
        print("ID\tPID\tSTATUS\tBUNDLE\tCREATED")
        for (_, state) in runs {
          let status: String
          if !state.isAlive {
            status = "stopped"
          } else if state.mainStarted == nil {
            status = "running"
          } else {
            status = OCIContract.status(state)
          }
          print("\(state.name)\t\(state.isAlive ? state.pid : 0)\t\(status)\t"
            + "\(state.bundle ?? "-")\t\(state.createdAt)")
        }
        return
      }
      for (_, state) in runs {
        let status: String
        if state.isAlive {
          status = state.isReady ? "ready" : "booting"
        } else {
          status = "orphan"
        }
        let ip = state.guestIP ?? "-"
        print("\(state.name)\t\(status)\tpid \(state.pid)\t\(state.image)\t\(ip)\t\(state.createdAt)")
      }

    case "exec":
      guard let name = arguments.next() else {
        throw HostError.invalid("usage: paca exec <run> [--] <command> [args...]")
      }
      let state = try RunState.find(name: name, home: home, root: runsRoot)
      guard state.isAlive else {
        throw RuntimeError.vm("run '\(name)' is not running; `paca ps` or `paca gc`")
      }
      var command = arguments.remaining()
      var processCwd = arguments.string("cwd")
      var processEnvironment: [String: String] = [:]
      var processUser = arguments.string("user")
      if let processFile = arguments.string("process") {
        let data = try Data(contentsOf: URL(fileURLWithPath: processFile))
        let process = try JSONDecoder().decode(BundleConfig.Process.self, from: data)
        command = process.args ?? []
        processCwd = OCIContract.mapCwd(
          process.cwd, rootfsHost: state.rootfsHostPath,
          mountPoint: state.rootfsGuestPath)
        processEnvironment = OCIContract.environment(process.env)
        if processUser == nil, let uid = process.user?.uid {
          processUser = String(uid)
        }
      } else if state.rootfsHostPath != nil {
        command = OCIContract.mapCommand(
          command, rootfsHost: state.rootfsHostPath,
          mountPoint: state.rootfsGuestPath)
        processCwd = OCIContract.mapCwd(
          processCwd, rootfsHost: state.rootfsHostPath,
          mountPoint: state.rootfsGuestPath)
      }
      guard !command.isEmpty else {
        throw HostError.invalid("usage: paca exec \(name) -- <command> [args...]")
      }
      let client = try ControlClient.connect(runDirectory: state.directoryURL, timeout: 10)
      let sources = SignalForwarder.install(client: client)
      defer {
        sources.forEach { $0.cancel() }
        client.close()
      }
      var environment = processEnvironment
      for entry in arguments.list("env") {
        guard let equals = entry.firstIndex(of: "=") else {
          throw HostError.invalid("--env expects KEY=VALUE, got '\(entry)'")
        }
        environment[String(entry[..<equals])] = String(entry[entry.index(after: equals)...])
      }
      let status = try client.exec(
        command: command,
        cwd: processCwd,
        environment: environment.isEmpty ? nil : environment,
        timeout: arguments.double("timeout") ?? 600,
        user: processUser,
        onStdout: { FileHandle.standardOutput.write($0) },
        onStderr: { FileHandle.standardError.write($0) })
      exit(status)

    case "cp":
      guard let source = arguments.next(), let destination = arguments.next() else {
        throw HostError.invalid("usage: paca cp <host-path> <run>:<guest-path> | paca cp <run>:<guest-path> <host-path>")
      }
      let guestSource = resolveGuestPath(source, home: home, root: runsRoot)
      let guestDestination = resolveGuestPath(destination, home: home, root: runsRoot)
      if let guestSource, guestDestination == nil {
        try copyOut(state: guestSource.0, guestPath: guestSource.1, hostPath: destination)
      } else if let guestDestination, guestSource == nil {
        try copyIn(state: guestDestination.0, hostPath: source, guestPath: guestDestination.1,
                   timeout: arguments.double("timeout") ?? 3600)
      } else {
        throw HostError.invalid(
          "exactly one side must be <run>:<path>; usage: paca cp <src> <dst>")
      }

    case "ip":
      guard let name = arguments.next() else {
        throw HostError.invalid("usage: paca ip <run>")
      }
      let state = try RunState.find(name: name, home: home, root: runsRoot)
      guard state.isAlive else {
        throw RuntimeError.vm("run '\(name)' is not running")
      }
      let client = try ControlClient.connect(runDirectory: state.directoryURL, timeout: 10)
      defer { client.close() }
      guard let address = try client.status().guestIP else {
        throw RuntimeError.network("run '\(name)' has no guest IP yet")
      }
      print(address)

    case "start":
      guard let name = arguments.next() else {
        throw HostError.invalid("usage: paca start <container-id>")
      }
      let state = try RunState.find(name: name, home: home, root: runsRoot)
      guard state.isAlive else {
        throw RuntimeError.vm("container '\(name)' is stopped")
      }
      guard let args = state.processArgs, !args.isEmpty else {
        throw HostError.invalid("'\(name)' has no OCI process; use `paca exec`")
      }
      let command = OCIContract.mapCommand(
        args, rootfsHost: state.rootfsHostPath, mountPoint: state.rootfsGuestPath)
      let cwd = OCIContract.mapCwd(
        state.processCwd, rootfsHost: state.rootfsHostPath,
        mountPoint: state.rootfsGuestPath)
      let environment = OCIContract.environment(state.processEnv)
      let stdout = arguments.string("stdout")
        ?? state.directoryURL.appendingPathComponent("stdout.log").path
      let stderr = arguments.string("stderr")
        ?? state.directoryURL.appendingPathComponent("stderr.log").path
      let client = try ControlClient.connect(runDirectory: state.directoryURL, timeout: 10)
      defer { client.close() }
      let started = try client.start(StartMessage(
        command: command, cwd: cwd,
        environment: environment.isEmpty ? nil : environment,
        stdout: stdout, stderr: stderr, user: state.processUser))
      if let pid = started.pid {
        print("started \(name) (guest pid \(pid))")
      } else {
        print("started \(name)")
      }

    case "state":
      guard let name = arguments.next() else {
        throw HostError.invalid("usage: paca state [--format json] <container-id>")
      }
      let state = try RunState.find(name: name, home: home, root: runsRoot)
      let format = arguments.string("format") ?? "json"
      if format == "json" {
        FileHandle.standardOutput.write(try OCIContract.stateJSON(state))
        FileHandle.standardOutput.write(Data("\n".utf8))
      } else {
        print("id: \(state.name)")
        print("status: \(OCIContract.status(state))")
        print("pid: \(state.pid)")
        if let bundle = state.bundle { print("bundle: \(bundle)") }
      }

    case "kill":
      guard let name = arguments.next() else {
        throw HostError.invalid("usage: paca kill <container-id> [signal]")
      }
      let signalText = arguments.next() ?? "TERM"
      guard let signal = OCIContract.signal(signalText) else {
        throw HostError.invalid("unknown signal '\(signalText)'")
      }
      let state = try RunState.find(name: name, home: home, root: runsRoot)
      guard state.isAlive else {
        throw RuntimeError.vm("container '\(name)' is stopped")
      }
      guard let pid = state.mainPID else {
        throw RuntimeError.vm("container '\(name)' has no running main process")
      }
      let client = try ControlClient.connect(runDirectory: state.directoryURL, timeout: 10)
      defer { client.close() }
      let status = try client.exec(
        command: ["/bin/sh", "-c", "kill -s \(signal) -- -\(pid) 2>/dev/null || kill -\(signal) -\(pid)"],
        timeout: 30, onStdout: { _ in }, onStderr: { _ in })
      guard status == 0 else {
        throw RuntimeError.vm("could not signal guest process group \(pid)")
      }

    case "delete":
      guard let name = arguments.next() else {
        throw HostError.invalid("usage: paca delete [--force] <container-id>")
      }
      let state = try RunState.find(name: name, home: home, root: runsRoot)
      let running = state.mainStarted == true && state.mainExit == nil && state.isAlive
      if running && !arguments.flag("force") {
        throw RuntimeError.vm("container '\(name)' is running (use --force)")
      }
      if state.isAlive {
        if let client = try? ControlClient.connect(
          runDirectory: state.directoryURL, timeout: 5) {
          try? client.stop()
          client.close()
        }
        try waitForStop(state, timeout: arguments.double("timeout") ?? 60)
      }
      guard !state.isAlive else {
        throw RuntimeError.vm("container '\(name)' did not stop; not deleting it")
      }
      try FileManager.default.removeItem(at: state.directoryURL)
      print("deleted \(name)")

    case "stop":
      guard let name = arguments.next() else {
        throw HostError.invalid("usage: paca stop <run>")
      }
      let state = try RunState.find(name: name, home: home, root: runsRoot)
      if state.isAlive {
        let client = try ControlClient.connect(runDirectory: state.directoryURL, timeout: 10)
        try client.stop()
        client.close()
      }
      try waitForStop(state, timeout: arguments.double("timeout") ?? 60)
      print("stopped \(name)")

    case "rm":
      guard let name = arguments.next() else {
        throw HostError.invalid("usage: paca rm <run>")
      }
      let state = try RunState.find(name: name, home: home, root: runsRoot)
      if state.isAlive {
        if let client = try? ControlClient.connect(runDirectory: state.directoryURL, timeout: 5) {
          try? client.stop()
          client.close()
        }
        try waitForStop(state, timeout: arguments.double("timeout") ?? 60)
      }
      guard !state.isAlive else {
        throw RuntimeError.vm("run '\(name)' did not stop; not removing it")
      }
      try FileManager.default.removeItem(at: state.directoryURL)
      print("removed \(name)")

    case "gc":
      let dryRun = arguments.flag("dry-run")
      let runs = try RunState.list(home: home, root: runsRoot)
      var removed = 0
      for (directory, state) in runs where !state.isAlive {
        if dryRun {
          print("would remove \(state.name) (orphan)")
        } else {
          try? FileManager.default.removeItem(at: directory)
          removed += 1
          print("removed \(state.name) (orphan)")
        }
      }
      // Ephemeral run directories have no run.json; only sweep old ones so a
      // concurrent `paca run` is never deleted out from under itself.
      let runsDirectory = (runsRoot ?? home)
        .appendingPathComponent("runs", isDirectory: true)
      let entries = (try? FileManager.default.contentsOfDirectory(
        at: runsDirectory, includingPropertiesForKeys: [.contentModificationDateKey])) ?? []
      for entry in entries {
        if FileManager.default.fileExists(
          atPath: entry.appendingPathComponent(RunState.stateName).path) { continue }
        let modified = (try? entry.resourceValues(forKeys: [.contentModificationDateKey])
          .contentModificationDate) ?? Date()
        guard Date().timeIntervalSince(modified) > 3600 else { continue }
        if dryRun {
          print("would remove \(entry.lastPathComponent) (stale ephemeral)")
        } else {
          try? FileManager.default.removeItem(at: entry)
          print("removed \(entry.lastPathComponent) (stale ephemeral)")
        }
      }
      if dryRun || removed == 0 {
        print("nothing else to collect")
      }

    default:
      throw HostError.invalid("unknown command \(subcommand)")
    }
  }

  static func registryCredentials(
    _ arguments: Arguments, registry: String
  ) throws -> RegistryCredentials? {
    try RegistryCredentials.load(
      registry: registry,
      username: arguments.string("username"),
      password: arguments.string("password"))
  }

  static func waitForStop(_ state: RunState, timeout: Double) throws {
    let deadline = Date().addingTimeInterval(timeout)
    while Date() < deadline {
      if !state.isAlive { return }
      Thread.sleep(forTimeInterval: 0.2)
    }
    throw RuntimeError.vm("run '\(state.name)' did not stop within \(Int(timeout))s")
  }

  static func resolveGuestPath(
    _ value: String, home: URL, root: URL? = nil
  ) -> (RunState, String)? {
    guard let colon = value.firstIndex(of: ":") else { return nil }
    let name = String(value[..<colon])
    let path = String(value[value.index(after: colon)...])
    guard !path.isEmpty, RunState.isValidName(name),
          let state = try? RunState.find(name: name, home: home, root: root) else {
      return nil
    }
    return (state, path)
  }

  static func tarParentAndBase(_ path: String) -> (parent: String, base: String) {
    let url = URL(fileURLWithPath: path).standardizedFileURL
    let parent = url.deletingLastPathComponent().path
    return (parent.isEmpty ? "/" : parent, url.lastPathComponent)
  }

  static func execStatus(
    state: RunState, command: [String], timeout: Double = 60
  ) throws -> Int32 {
    let client = try ControlClient.connect(runDirectory: state.directoryURL, timeout: 10)
    defer { client.close() }
    return try client.exec(
      command: command, timeout: timeout,
      onStdout: { _ in }, onStderr: { FileHandle.standardError.write($0) })
  }

  static func copyIn(
    state: RunState, hostPath: String, guestPath: String, timeout: Double
  ) throws {
    var isDirectory: ObjCBool = false
    guard FileManager.default.fileExists(atPath: hostPath, isDirectory: &isDirectory) else {
      throw HostError.invalid("no such file or directory: \(hostPath)")
    }
    let client = try ControlClient.connect(runDirectory: state.directoryURL, timeout: 10)
    let sources = SignalForwarder.install(client: client)
    defer {
      sources.forEach { $0.cancel() }
      client.close()
    }

    let status: Int32
    if isDirectory.boolValue {
      // Directory: copy its contents into the guest path.
      let tar = Process()
      tar.executableURL = URL(fileURLWithPath: "/usr/bin/tar")
      tar.arguments = ["-C", hostPath, "-cf", "-", "."]
      let pipe = Pipe()
      tar.standardOutput = pipe
      tar.standardError = FileHandle.standardError
      try tar.run()
      try? pipe.fileHandleForWriting.close()
      let command = "mkdir -p \(SSHRunner.shellQuote(guestPath)) && "
        + "exec /usr/bin/tar -xf - -C \(SSHRunner.shellQuote(guestPath))"
      status = try client.exec(
        command: ["/bin/sh", "-c", command], timeout: timeout,
        stdin: pipe.fileHandleForReading,
        onStdout: { FileHandle.standardOutput.write($0) },
        onStderr: { FileHandle.standardError.write($0) })
      tar.waitUntilExit()
      guard tar.terminationStatus == 0 else {
        throw RuntimeError.ssh("host tar failed with \(tar.terminationStatus)")
      }
    } else {
      // File: stream the bytes into the exact guest path.
      let destination = URL(fileURLWithPath: guestPath).standardizedFileURL
      let parent = destination.deletingLastPathComponent().path
      let command = "mkdir -p \(SSHRunner.shellQuote(parent)) && "
        + "exec /bin/cat > \(SSHRunner.shellQuote(destination.path))"
      let input = try FileHandle(forReadingFrom: URL(fileURLWithPath: hostPath))
      defer { try? input.close() }
      status = try client.exec(
        command: ["/bin/sh", "-c", command], timeout: timeout, stdin: input,
        onStdout: { FileHandle.standardOutput.write($0) },
        onStderr: { FileHandle.standardError.write($0) })
    }
    guard status == 0 else {
      throw RuntimeError.ssh("copy-in failed with status \(status)")
    }
  }

  static func copyOut(state: RunState, guestPath: String, hostPath: String) throws {
    let isDirectory = try execStatus(
      state: state, command: ["/bin/sh", "-c", "test -d \(SSHRunner.shellQuote(guestPath))"]) == 0
    let (parent, base) = tarParentAndBase(guestPath)
    let command: [String] = isDirectory
      ? ["/usr/bin/tar", "-cf", "-", "-C", guestPath, "."]
      : ["/usr/bin/tar", "-cf", "-", "-C", parent, base]

    try FileManager.default.createDirectory(
      atPath: hostPath, withIntermediateDirectories: true)
    let tar = Process()
    tar.executableURL = URL(fileURLWithPath: "/usr/bin/tar")
    tar.arguments = ["-xf", "-", "-C", hostPath]
    let pipe = Pipe()
    tar.standardInput = pipe
    tar.standardError = FileHandle.standardError
    try tar.run()

    let client = try ControlClient.connect(runDirectory: state.directoryURL, timeout: 10)
    let sources = SignalForwarder.install(client: client)
    defer {
      sources.forEach { $0.cancel() }
      client.close()
    }
    let status = try client.exec(
      command: command, timeout: 3600,
      onStdout: { data in
        do { try pipe.fileHandleForWriting.write(contentsOf: data) } catch {
          FileHandle.standardError.write(Data("copy-out pipe: \(error)\n".utf8))
        }
      },
      onStderr: { FileHandle.standardError.write($0) })
    try? pipe.fileHandleForWriting.close()
    tar.waitUntilExit()
    guard tar.terminationStatus == 0, status == 0 else {
      throw RuntimeError.ssh("copy-out failed (guest tar \(status), host tar \(tar.terminationStatus))")
    }
  }

  static func defaultAgentBinary() -> URL {
    if let executable = Bundle.main.executableURL {
      return executable.deletingLastPathComponent().appendingPathComponent("paca-agent")
    }
    return URL(fileURLWithPath: ".build/release/paca-agent")
  }

  @MainActor
  static func runCommand(_ arguments: Arguments) async throws {
    guard let image = arguments.next() else {
      throw HostError.invalid("usage: paca run <image> [--] <command> [args...]")
    }
    let command = arguments.remaining()
    guard !command.isEmpty else {
      throw HostError.invalid("usage: paca run \(image) -- <command> [args...]")
    }
    let home = arguments.string("home").map { URL(fileURLWithPath: $0, isDirectory: true) }
      ?? PacaHome.root
    let explicitPassword = arguments.string("password")
    let password = explicitPassword
      ?? ProcessInfo.processInfo.environment["PACA_GUEST_PASSWORD"]
      ?? "admin"
    let imageDirectory = home
      .appendingPathComponent("vms", isDirectory: true)
      .appendingPathComponent(image, isDirectory: true)
    let prepared = ImagePreparation.marker(in: imageDirectory) != nil
    if !prepared, explicitPassword == nil,
       ProcessInfo.processInfo.environment["PACA_GUEST_PASSWORD"] == nil {
      FileHandle.standardError.write(Data((
        "note: image is not prepared, falling back to SSH with the default guest password; "
          + "--password selects another, and `paca image prepare \(image)` installs the agent.\n"
        ).utf8))
    }
    var shares: [ShareSpec] = []
    var tags = Set<String>()
    for (index, raw) in arguments.list("share").enumerated() {
      let share = try ShareSpec.parse(raw, index: index)
      guard tags.insert(share.tag).inserted else {
        throw HostError.invalid("duplicate share tag '\(share.tag)'")
      }
      shares.append(share)
    }
    let options = RunOptions(
      image: image,
      command: command,
      home: home,
      user: arguments.string("user"),
      password: password,
      timeout: arguments.double("timeout") ?? 600,
      bootTimeout: arguments.double("boot-timeout") ?? 180,
      keep: arguments.flag("keep"),
      cpuCount: arguments.int("cpu"),
      memoryMiB: arguments.int("memory"),
      shares: shares)
    let status = try await RunSession.run(options)
    exit(status)
  }

  static let imageUsage = """
    paca image — OCI image handling (R0)

    usage:
      paca run <image> [--] <command> [args...] [--user <user>] [--password <password>]
          [--timeout <seconds>] [--boot-timeout <seconds>] [--memory <MiB>] [--cpu <n>]
          [--home <path>] [--keep] [--share <host-dir>[:<tag>][:ro]]...
      paca image prepare <image> [--agent <path>] [--password <password>] [--port <n>]
          [--timeout <seconds>] [--home <path>] [--force] [--keep]
      paca image pull <reference> [--name <name>] [--home <path>] [--store <path>] [--force]
          [--username <user> --password <pass>]
      paca image push <image> [--to <reference>] [--home <path>] [--store <path>]
          [--username <user> --password <pass>]
      paca image resolve <reference> [--store <path>] [--username --password]
      paca image inspect <image|reference> [--remote] [--home <path>] [--username --password]
      paca image unpack <reference> [--name <name>] [--platform <os>/<arch>] [--force]
          [--home <path>] [--store <path>] [--username --password]
      paca image list [--home <path>]
      paca image rm <image> [--home <path>]
      paca image prune [--dry-run] [--home <path>] [--store <path>]
      paca image store [--store <path>]

    pull resolves the reference, verifies every blob digest, and assembles a
    tart-compatible VM directory (config.json, disk.img, nvram.bin) under
    <home>/vms/<name>. Default home is $PACA_HOME or ~/.paca. Pulls take a
    per-image lock; a second pull of the same name fails instead of racing.
    rm deletes a local image directory; prune removes blobs no manifest
    references (shared store locks keep it from racing a pull or push).
    push uploads the image's manifest and blobs; --to defaults to its source
    reference. --username/--password, PACA_REGISTRY_USERNAME/PASSWORD, or the
    Docker config auths (~/.docker/config.json) supply credentials. Registry
    hosts on loopback use HTTP; others HTTPS unless PACA_INSECURE_REGISTRY
    lists them.
    prepare installs paca-agent and a launchd job into an assembled image; runs
    of a prepared image use the agent over vsock instead of SSH.
    unpack extracts a Linux OCI image into <home>/rootfs/<name> (default
    linux/arm64), applying layers and whiteouts for a chroot/job root.
    resolve only fetches the manifest (useful for inspecting an image).
    """

  static let usage = """
    paca — macOS OCI runtime (see #6)

    usage:
      paca run <image> [--] <command> [args...]
      paca create <image> [--name <name>] [--publish <host>:<guest>]...
                          [--share <host-dir>[:<tag>][:ro]]... [--password <password>]
                                              (publish maps 127.0.0.1:<host> to the guest;
                                               share mounts a directory at /Volumes/paca/<tag>)
                                              then: paca exec <name> -- <command>
      paca create --bundle <dir> [--image <image>] [--pid-file <path>] <id>
      paca start <id> | paca state [--format json|text] <id>
      paca kill <id> [signal] | paca delete [--force] <id>
      paca exec [--process <process.json>] [--user <user>] <id> -- <command>
                                              (OCI runtime-spec mapping; see docs/oci-contract.md)
      paca ps | paca ps <name> [--format json] | paca list [--format json]
      paca stop <name> | paca rm <name>
      paca gc [--dry-run]
                                              (--root <dir> relocates run state for the
                                               OCI verbs; images stay in --home)
      paca cp <host-path> <run>:<guest-path>     (and the reverse direction)
      paca ip <name>
      paca image resolve|pull|prepare|store|list ...
      paca bench e1|e2|e3|e4|e5|all|probe-a|probe-b|probe-cap|raw-headless|raw-restore ...
      paca bench machine|version|selftest

    `paca bench` is the diagnostics harness; its target numbers are historical.

    usage:
      paca bench machine
      paca bench e1|e2|e3|e4|e5|all --base <tart-vm>
          [--samples N] [--warmup N] [--memory MB] [--cpu N]
          [--density 4,8] [--fixture <git-repo>] [--run-id <id>]
      paca bench probe-a --base <tart-vm> [--samples N]   # state save/restore
      paca bench probe-b --base <tart-vm> [--samples N]   # headless (tart)
      paca bench probe-cap --base <tart-vm>                # concurrent-VM cap
      paca bench raw-headless --vm <tart-vm> [--seconds N] [--graphics]
      paca bench raw-restore --vm <tart-vm> [--boot-seconds N] [--cycles N]

    Results are written to bench/runs/<run-id>/ (results.csv, samples.csv,
    machine.json, run.json, README.md). Run from the repository root.

    `raw-*` commands use Virtualization.framework directly and need the binary
    to be signed with bench/paca.entitlements (see Scripts/build.sh).
    """
}

final class Arguments {
  /// Boolean switches never consume the following token.
  private static let booleanFlags: Set<String> = [
    "force", "dry-run", "remote", "debug", "version",
  ]

  static let version = "paca 0.1.0 (OCI protocol v1)"
  private var values: [String]
  private var flags: Set<String> = []
  private var options: [String: String] = [:]
  private var multi: [String: [String]] = [:]

  init(_ values: [String]) {
    var remaining: [String] = []
    var index = 0
    while index < values.count {
      let value = values[index]
      if value == "--" {
        remaining.append(contentsOf: values[(index + 1)...])
        break
      }
      if value.hasPrefix("--") {
        let body = value.dropFirst(2)
        if let equals = body.firstIndex(of: "=") {
          let key = String(body[..<equals])
          let value = String(body[body.index(after: equals)...])
          options[key] = value
          multi[key, default: []].append(value)
        } else if Self.booleanFlags.contains(String(body)) {
          flags.insert(String(body))
        } else if index + 1 < values.count, !values[index + 1].hasPrefix("-") {
          let key = String(body)
          let value = values[index + 1]
          options[key] = value
          multi[key, default: []].append(value)
          index += 1
        } else {
          flags.insert(String(body))
        }
      } else {
        remaining.append(value)
      }
      index += 1
    }
    self.values = remaining
  }

  func next() -> String? {
    guard !values.isEmpty else { return nil }
    return values.removeFirst()
  }

  func remaining() -> [String] {
    let rest = values
    values.removeAll()
    return rest
  }

  func string(_ key: String) -> String? { options[key] }
  func list(_ key: String) -> [String] { multi[key] ?? [] }
  func int(_ key: String) -> Int? { options[key].flatMap { Int($0) } }
  func double(_ key: String) -> Double? { options[key].flatMap(Double.init) }
  func flag(_ key: String) -> Bool { flags.contains(key) }

  func required(_ key: String) throws -> String {
    guard let value = options[key], !value.isEmpty else {
      throw HostError.invalid("missing --\(key)")
    }
    return value
  }
}


/// Forwards SIGINT/SIGTERM/SIGHUP from `paca exec` to the guest process through
/// the control connection. A separate non-actor type keeps the dispatch
/// handlers off the main actor.
enum SignalForwarder {
  static func install(client: ControlClient) -> [DispatchSourceSignal] {
    signal(SIGINT, SIG_IGN)
    signal(SIGTERM, SIG_IGN)
    signal(SIGHUP, SIG_IGN)
    var sources: [DispatchSourceSignal] = []
    for signum in [SIGINT, SIGTERM, SIGHUP] {
      let source = DispatchSource.makeSignalSource(signal: signum, queue: .global())
      source.setEventHandler {
        if ProcessInfo.processInfo.environment["PACA_DEBUG"] != nil {
          FileHandle.standardError.write(Data("paca: forwarding signal \(signum)\n".utf8))
        }
        do { try client.sendSignal(Int32(signum)) } catch {
          FileHandle.standardError.write(Data("paca: signal forwarding failed: \(error)\n".utf8))
        }
      }
      source.resume()
      sources.append(source)
    }
    return sources
  }
}
