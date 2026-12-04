import Foundation

public struct Platform: Codable, Equatable, CustomStringConvertible {
  public var architecture: String
  public var os: String
  public var variant: String?

  public var description: String {
    var result = "\(os)/\(architecture)"
    if let variant { result += "/\(variant)" }
    return result
  }
}

public struct ManifestDescriptor: Codable, Equatable {
  public var mediaType: String
  public var digest: String
  public var size: Int
  public var platform: Platform?
  public var annotations: [String: String]?
}

public struct ManifestIndex: Codable {
  public var schemaVersion: Int?
  public var mediaType: String?
  public var manifests: [ManifestDescriptor]
}

public struct ImageManifest: Codable {
  public struct Descriptor: Codable, Equatable {
    public var mediaType: String
    public var digest: String
    public var size: Int
    public var annotations: [String: String]?
  }

  public var schemaVersion: Int?
  public var mediaType: String?
  public var config: Descriptor?
  public var layers: [Descriptor]?
  public var annotations: [String: String]?
}

public struct ResolvedImage {
  public var reference: Reference
  public var platform: Platform?
  public var mediaType: String
  public var digest: Digest
  public var manifest: ImageManifest
  public var manifestBytes: Data
  public var indexDigest: Digest?
}

public enum RegistryError: Error, CustomStringConvertible {
  case unsupportedHTTP(status: Int, body: String)
  case invalidManifest(String)
  case noMatchingPlatform(reference: String, available: [String])
  case authentication(String)
  case invalidAuthChallenge(String)

  public var description: String {
    switch self {
    case .unsupportedHTTP(let status, let body):
      return "registry returned HTTP \(status): \(body.prefix(500))"
    case .invalidManifest(let message):
      return "invalid manifest: \(message)"
    case .noMatchingPlatform(let reference, let available):
      return "no darwin/arm64 manifest for \(reference); available: "
        + (available.isEmpty ? "none" : available.joined(separator: ", "))
    case .authentication(let message):
      return "registry authentication failed: \(message)"
    case .invalidAuthChallenge(let header):
      return "could not parse WWW-Authenticate: \(header)"
    }
  }
}

/// A minimal OCI distribution client: anonymous bearer-token auth, manifest
/// resolution, and platform selection. It does not fetch layers yet.
public final class RegistryClient {
  public static let manifestAccept = [
    "application/vnd.oci.image.index.v1+json",
    "application/vnd.oci.image.manifest.v1+json",
    "application/vnd.docker.distribution.manifest.list.v2+json",
    "application/vnd.docker.distribution.manifest.v2+json",
  ].joined(separator: ", ")

  public let reference: Reference
  private let session: URLSession
  private var token: String?

  public init(reference: Reference, session: URLSession = .shared) {
    self.reference = reference
    self.session = session
  }

  /// Resolves the reference to a concrete macOS manifest. If the registry
  /// returns an index, the darwin/arm64 entry is selected and fetched.
  public func resolve() async throws -> ResolvedImage {
    let (bytes, contentType) = try await fetchManifest(reference.referenceOrTag)
    let digest = Digest.sha256(bytes)

    if let pinned = reference.digest, pinned != digest {
      throw DigestError.mismatch(expected: pinned, actual: digest)
    }

    if Self.isIndex(contentType: contentType, bytes: bytes) {
      let index = try JSONDecoder().decode(ManifestIndex.self, from: bytes)
      let descriptor = try Self.selectMacOS(index, reference: reference.description)
      guard let platform = descriptor.platform else {
        throw RegistryError.invalidManifest("selected descriptor has no platform")
      }
      guard let expected = Digest(string: descriptor.digest) else {
        throw RegistryError.invalidManifest("bad digest \(descriptor.digest)")
      }
      let (childBytes, childType) = try await fetchManifest(descriptor.digest)
      let childDigest = Digest.sha256(childBytes)
      guard childDigest == expected else {
        throw DigestError.mismatch(expected: expected, actual: childDigest)
      }
      let manifest = try JSONDecoder().decode(ImageManifest.self, from: childBytes)
      return ResolvedImage(
        reference: reference, platform: platform, mediaType: childType,
        digest: childDigest, manifest: manifest, manifestBytes: childBytes, indexDigest: digest)
    }

    let manifest = try JSONDecoder().decode(ImageManifest.self, from: bytes)
    return ResolvedImage(
      reference: reference, platform: nil, mediaType: contentType, digest: digest,
      manifest: manifest, manifestBytes: bytes, indexDigest: nil)
  }

  static func isIndex(contentType: String, bytes: Data) -> Bool {
    if contentType.contains("image.index") || contentType.contains("manifest.list") {
      return true
    }
    guard let object = try? JSONSerialization.jsonObject(with: bytes) as? [String: Any] else {
      return false
    }
    return object["manifests"] != nil
  }

  /// Selects a macOS guest manifest. v1 supports darwin/arm64 only, and fails
  /// loudly rather than silently running an incompatible image.
  public static func selectMacOS(
    _ index: ManifestIndex, reference: String = "index"
  ) throws -> ManifestDescriptor {
    if let match = index.manifests.first(where: {
      $0.platform?.os == "darwin" && $0.platform?.architecture == "arm64"
    }) {
      return match
    }
    let available = index.manifests.compactMap { $0.platform?.description }
    throw RegistryError.noMatchingPlatform(reference: reference, available: available)
  }

  private func fetchManifest(_ reference: String) async throws -> (Data, String) {
    let url = URL(string: "https://\(self.reference.apiHost)/v2/\(self.reference.repository)/manifests/\(reference)")!
    var request = URLRequest(url: url)
    request.setValue(Self.manifestAccept, forHTTPHeaderField: "Accept")
    let (data, http) = try await authorizedData(request)
    guard http.statusCode == 200 else {
      throw RegistryError.unsupportedHTTP(
        status: http.statusCode, body: String(data: data, encoding: .utf8) ?? "")
    }
    let contentType = (http.value(forHTTPHeaderField: "Content-Type") ?? "")
      .split(separator: ";").first.map(String.init)?
      .trimmingCharacters(in: .whitespaces) ?? ""
    return (data, contentType)
  }

  /// Downloads and verifies one blob (config, disk chunk or NVRAM).
  public func fetchBlob(_ digest: Digest, expectedSize: Int? = nil) async throws -> Data {
    guard let url = URL(
      string: "https://\(reference.apiHost)/v2/\(reference.repository)/blobs/\(digest.string)")
    else {
      throw RegistryError.invalidManifest("could not build blob URL for \(digest)")
    }
    let (fileURL, http) = try await authorizedDownload(URLRequest(url: url))
    defer { try? FileManager.default.removeItem(at: fileURL) }
    guard http.statusCode == 200 else {
      let body = (try? String(contentsOf: fileURL, encoding: .utf8)) ?? ""
      throw RegistryError.unsupportedHTTP(status: http.statusCode, body: body)
    }
    let actual = try Digest.hashFile(fileURL)
    guard actual == digest else {
      throw DigestError.mismatch(expected: digest, actual: actual)
    }
    if let expectedSize, expectedSize > 0 {
      let attributes = try FileManager.default.attributesOfItem(atPath: fileURL.path)
      let size = (attributes[.size] as? NSNumber)?.intValue ?? -1
      guard size == expectedSize else {
        throw RegistryError.invalidManifest(
          "blob \(digest) is \(size) bytes, manifest says \(expectedSize)")
      }
    }
    return try Data(contentsOf: fileURL)
  }

  private func authorizedData(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
    var request = request
    if let token {
      request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
    }
    var (data, response) = try await session.data(for: request)
    guard var http = response as? HTTPURLResponse else {
      throw RegistryError.invalidManifest("non-HTTP response from \(request.url?.absoluteString ?? "?")")
    }
    if http.statusCode == 401 {
      let fresh = try await refreshToken(http)
      request.setValue("Bearer \(fresh)", forHTTPHeaderField: "Authorization")
      (data, response) = try await session.data(for: request)
      guard let retried = response as? HTTPURLResponse else {
        throw RegistryError.invalidManifest("non-HTTP response on retry")
      }
      http = retried
    }
    return (data, http)
  }

  private func authorizedDownload(_ request: URLRequest) async throws -> (URL, HTTPURLResponse) {
    var request = request
    if let token {
      request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
    }
    var (fileURL, response) = try await session.download(for: request)
    guard var http = response as? HTTPURLResponse else {
      throw RegistryError.invalidManifest("non-HTTP response from \(request.url?.absoluteString ?? "?")")
    }
    if http.statusCode == 401 {
      let fresh = try await refreshToken(http)
      request.setValue("Bearer \(fresh)", forHTTPHeaderField: "Authorization")
      (fileURL, response) = try await session.download(for: request)
      guard let retried = response as? HTTPURLResponse else {
        throw RegistryError.invalidManifest("non-HTTP response on retry")
      }
      http = retried
    }
    return (fileURL, http)
  }

  private func refreshToken(_ response: HTTPURLResponse) async throws -> String {
    let header = response.value(forHTTPHeaderField: "WWW-Authenticate") ?? ""
    guard let challenge = AuthChallenge.parse(header),
          challenge.scheme.lowercased() == "bearer" else {
      throw RegistryError.invalidAuthChallenge(header)
    }
    let fresh = try await fetchToken(challenge)
    token = fresh
    return fresh
  }

  private func fetchToken(_ challenge: AuthChallenge) async throws -> String {
    guard let realm = challenge.parameters["realm"], var components = URLComponents(string: realm) else {
      throw RegistryError.authentication("challenge has no usable realm")
    }
    var items: [URLQueryItem] = []
    if let service = challenge.parameters["service"] {
      items.append(URLQueryItem(name: "service", value: service))
    }
    let scope = challenge.parameters["scope"]
      ?? "repository:\(reference.repository):pull"
    items.append(URLQueryItem(name: "scope", value: scope))
    components.queryItems = (components.queryItems ?? []) + items
    guard let url = components.url else {
      throw RegistryError.authentication("could not build token URL from \(realm)")
    }

    let (data, response) = try await session.data(from: url)
    guard let http = response as? HTTPURLResponse, http.statusCode == 200 else {
      let code = (response as? HTTPURLResponse)?.statusCode ?? -1
      let body = String(data: data, encoding: .utf8) ?? ""
      throw RegistryError.authentication("token endpoint HTTP \(code): \(body.prefix(300))")
    }
    struct TokenResponse: Decodable {
      var token: String?
      var access_token: String?
    }
    let decoded = try JSONDecoder().decode(TokenResponse.self, from: data)
    guard let token = decoded.token ?? decoded.access_token, !token.isEmpty else {
      throw RegistryError.authentication("token response had no token")
    }
    return token
  }
}

/// The small subset of RFC 7235 `WWW-Authenticate` that registries use.
public struct AuthChallenge: Equatable {
  public var scheme: String
  public var parameters: [String: String]

  public static func parse(_ header: String) -> AuthChallenge? {
    let trimmed = header.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty else { return nil }
    guard let space = trimmed.firstIndex(of: " ") else {
      return AuthChallenge(scheme: trimmed, parameters: [:])
    }
    let scheme = String(trimmed[..<space])
    let rest = trimmed[trimmed.index(after: space)...]
    var parameters: [String: String] = [:]
    var key = ""
    var value = ""
    var inQuotes = false
    var hasValue = false

    func commit() {
      if !key.isEmpty {
        parameters[key.lowercased()] = value
      }
      key = ""
      value = ""
      hasValue = false
    }

    for character in rest {
      if inQuotes {
        if character == "\"" {
          inQuotes = false
        } else {
          value.append(character)
        }
        continue
      }
      switch character {
      case "\"":
        inQuotes = true
      case "=":
        hasValue = true
      case ",":
        commit()
      case " ":
        continue
      default:
        if hasValue {
          value.append(character)
        } else {
          key.append(character)
        }
      }
    }
    commit()
    return AuthChallenge(scheme: scheme, parameters: parameters)
  }
}
