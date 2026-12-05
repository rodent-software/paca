import Foundation

public struct RegistryCredentials: Equatable, Sendable {
  public var username: String
  public var password: String

  public init(username: String, password: String) {
    self.username = username
    self.password = password
  }

  public var basicHeader: String {
    let encoded = Data("\(username):\(password)".utf8).base64EncodedString()
    return "Basic \(encoded)"
  }

  /// Explicit flags win, then PACA_REGISTRY_USERNAME/PASSWORD, then the Docker
  /// config at $DOCKER_CONFIG/config.json or ~/.docker/config.json.
  public static func load(
    registry: String,
    username: String? = nil,
    password: String? = nil,
    environment: [String: String] = ProcessInfo.processInfo.environment
  ) throws -> RegistryCredentials? {
    if let username, let password {
      return RegistryCredentials(username: username, password: password)
    }
    if username != nil || password != nil {
      throw RegistryAuthError.incompleteFlags
    }
    if let username = environment["PACA_REGISTRY_USERNAME"],
       let password = environment["PACA_REGISTRY_PASSWORD"] {
      return RegistryCredentials(username: username, password: password)
    }
    let path = dockerConfigPath(environment: environment)
    guard let data = try? Data(contentsOf: URL(fileURLWithPath: path)),
          let object = dockerConfigObject(data) else {
      return nil
    }
    // Docker prefers credential helpers over static auths.
    if let helper = helperName(registry: registry, config: object),
       let credentials = runHelper(
         helper, server: helperServer(registry), environment: environment) {
      return credentials
    }
    return parseDockerConfigObject(object)[registry]
  }

  static func helperServer(_ registry: String) -> String {
    registry == "docker.io" ? "https://index.docker.io/v1/" : registry
  }

  static func helperName(registry: String, config: [String: Any]) -> String? {
    if let helpers = config["credHelpers"] as? [String: String],
       let helper = helpers[registry], !helper.isEmpty {
      return helper
    }
    if let store = config["credsStore"] as? String, !store.isEmpty {
      return store
    }
    return nil
  }

  /// Runs `docker-credential-<helper> get`, the Docker credential-helper
  /// protocol. Returns nil when the helper is missing, fails, or answers with
  /// something unusable.
  static func runHelper(
    _ helper: String, server: String, environment: [String: String]
  ) -> RegistryCredentials? {
    let name = helper.hasPrefix("docker-credential-")
      ? helper : "docker-credential-\(helper)"
    guard let executable = findExecutable(
      name, path: environment["PATH"] ?? "/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin")
    else { return nil }

    let process = Process()
    process.executableURL = URL(fileURLWithPath: executable)
    process.arguments = ["get"]
    process.environment = environment
    let input = Pipe()
    let output = Pipe()
    process.standardInput = input
    process.standardOutput = output
    process.standardError = FileHandle.nullDevice
    do { try process.run() } catch { return nil }
    input.fileHandleForWriting.write(Data((server + "\n").utf8))
    try? input.fileHandleForWriting.close()
    process.waitUntilExit()
    guard process.terminationStatus == 0 else { return nil }
    let data = output.fileHandleForReading.readDataToEndOfFile()
    guard let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
          let username = object["Username"] as? String,
          let secret = object["Secret"] as? String,
          !username.isEmpty else {
      return nil
    }
    return RegistryCredentials(username: username, password: secret)
  }

  static func findExecutable(_ name: String, path: String) -> String? {
    for directory in path.split(separator: ":") {
      let candidate = URL(fileURLWithPath: String(directory))
        .appendingPathComponent(name).path
      if FileManager.default.isExecutableFile(atPath: candidate) { return candidate }
    }
    return nil
  }

  public static func dockerConfigPath(
    environment: [String: String] = ProcessInfo.processInfo.environment
  ) -> String {
    if let directory = environment["DOCKER_CONFIG"] {
      return URL(fileURLWithPath: directory).appendingPathComponent("config.json").path
    }
    return FileManager.default.homeDirectoryForCurrentUser
      .appendingPathComponent(".docker/config.json").path
  }

  /// Reads `auths` entries with an `auth` base64 field. Credential helpers are
  /// intentionally not executed.
  public static func parseDockerConfig(_ data: Data) -> [String: RegistryCredentials] {
    guard let object = dockerConfigObject(data) else { return [:] }
    return parseDockerConfigObject(object)
  }

  static func dockerConfigObject(_ data: Data) -> [String: Any]? {
    try? JSONSerialization.jsonObject(with: data) as? [String: Any]
  }

  static func parseDockerConfigObject(
    _ object: [String: Any]
  ) -> [String: RegistryCredentials] {
    guard let auths = object["auths"] as? [String: Any] else { return [:] }
    var result: [String: RegistryCredentials] = [:]
    for (key, value) in auths {
      guard let entry = value as? [String: Any],
            let encoded = entry["auth"] as? String,
            let decoded = Data(base64Encoded: encoded),
            let text = String(data: decoded, encoding: .utf8),
            let colon = text.firstIndex(of: ":") else { continue }
      let credentials = RegistryCredentials(
        username: String(text[..<colon]),
        password: String(text[text.index(after: colon)...]))
      for alias in aliases(for: key) {
        result[alias] = credentials
      }
    }
    return result
  }

  static func aliases(for key: String) -> [String] {
    var host = key
    for prefix in ["https://", "http://"] where host.hasPrefix(prefix) {
      host.removeFirst(prefix.count)
    }
    if host.hasSuffix("/v1/") { host.removeLast(4) }
    if host.hasSuffix("/") { host.removeLast() }
    if host == "index.docker.io" || host == "registry-1.docker.io" {
      return ["docker.io", "index.docker.io", "registry-1.docker.io"]
    }
    return [host]
  }
}

public enum RegistryAuthError: Error, CustomStringConvertible {
  case incompleteFlags

  public var description: String {
    switch self {
    case .incompleteFlags:
      return "--username and --password must be passed together"
    }
  }
}
