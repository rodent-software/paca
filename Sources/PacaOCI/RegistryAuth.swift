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
    guard let data = try? Data(contentsOf: URL(fileURLWithPath: path)) else {
      return nil
    }
    return parseDockerConfig(data)[registry]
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
    guard let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
          let auths = object["auths"] as? [String: Any] else {
      return [:]
    }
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
