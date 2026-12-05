import Foundation

public struct Platform: Codable, Equatable, CustomStringConvertible {
  public var architecture: String
  public var os: String
  public var variant: String?

  public init(architecture: String, os: String, variant: String? = nil) {
    self.architecture = architecture
    self.os = os
    self.variant = variant
  }

  /// `os/architecture` or `os/architecture/variant`.
  public init?(parsing text: String) {
    let parts = text.split(separator: "/").map(String.init)
    guard parts.count == 2 || parts.count == 3 else { return nil }
    self.init(
      architecture: parts[1], os: parts[0],
      variant: parts.count == 3 ? parts[2] : nil)
  }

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
public final class RegistryClient: @unchecked Sendable {
  public static let manifestAccept = [
    "application/vnd.oci.image.index.v1+json",
    "application/vnd.oci.image.manifest.v1+json",
    "application/vnd.docker.distribution.manifest.list.v2+json",
    "application/vnd.docker.distribution.manifest.v2+json",
  ].joined(separator: ", ")

  public let reference: Reference
  public let credentials: RegistryCredentials?
  private let session: URLSession
  private var token: String?
  private var basicHeader: String?

  public init(
    reference: Reference, credentials: RegistryCredentials? = nil,
    session: URLSession = .shared
  ) {
    self.reference = reference
    self.credentials = credentials
    self.session = session
    self.basicHeader = credentials?.basicHeader
  }

  /// Registries on loopback are plain HTTP (local test registries); everything
  /// else is HTTPS unless listed in PACA_INSECURE_REGISTRY.
  public var scheme: String {
    let host = reference.apiHost
    if Self.insecureHosts().contains(host) { return "http" }
    if host == "localhost" || host.hasPrefix("localhost:")
      || host.hasPrefix("127.") || host.hasPrefix("[::1]") {
      return "http"
    }
    return "https"
  }

  static func insecureHosts(
    environment: [String: String] = ProcessInfo.processInfo.environment
  ) -> Set<String> {
    let value = environment["PACA_INSECURE_REGISTRY"] ?? ""
    return Set(value.split(whereSeparator: { $0 == "," || $0 == " " }).map(String.init))
  }

  /// Resolves the reference to a concrete macOS manifest. If the registry
  /// returns an index, the darwin/arm64 entry is selected and fetched.
  public func resolve() async throws -> ResolvedImage {
    try await resolve(platform: Platform(architecture: "arm64", os: "darwin"))
  }

  /// Resolves a concrete manifest for any platform. An index selects the
  /// matching os/architecture entry; a single manifest is returned as-is.
  public func resolve(platform requested: Platform) async throws -> ResolvedImage {
    let (bytes, contentType) = try await fetchManifest(reference.referenceOrTag)
    let digest = Digest.sha256(bytes)

    if let pinned = reference.digest, pinned != digest {
      throw DigestError.mismatch(expected: pinned, actual: digest)
    }

    if Self.isIndex(contentType: contentType, bytes: bytes) {
      let index = try JSONDecoder().decode(ManifestIndex.self, from: bytes)
      let descriptor = try Self.select(
        index, platform: requested, reference: reference.description)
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
      reference: reference, platform: requested, mediaType: contentType, digest: digest,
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
    try select(
      index, platform: Platform(architecture: "arm64", os: "darwin"),
      reference: reference)
  }

  /// Selects a descriptor matching both os and architecture.
  public static func select(
    _ index: ManifestIndex, platform: Platform, reference: String = "index"
  ) throws -> ManifestDescriptor {
    if let match = index.manifests.first(where: {
      $0.platform?.os == platform.os && $0.platform?.architecture == platform.architecture
    }) {
      return match
    }
    let available = index.manifests.compactMap { $0.platform?.description }
    throw RegistryError.noMatchingPlatform(reference: reference, available: available)
  }

  private func fetchManifest(_ reference: String) async throws -> (Data, String) {
    let url = URL(string: "\(scheme)://\(self.reference.apiHost)/v2/\(self.reference.repository)/manifests/\(reference)")!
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
      string: "\(scheme)://\(reference.apiHost)/v2/\(reference.repository)/blobs/\(digest.string)")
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

  func applyAuthorization(_ request: inout URLRequest) {
    if let token {
      request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
    } else if let basicHeader {
      request.setValue(basicHeader, forHTTPHeaderField: "Authorization")
    }
  }

  private func authorizedData(
    _ request: URLRequest, actions: String = "pull"
  ) async throws -> (Data, HTTPURLResponse) {
    var request = request
    applyAuthorization(&request)
    var (data, response) = try await session.data(for: request)
    guard var http = response as? HTTPURLResponse else {
      throw RegistryError.invalidManifest("non-HTTP response from \(request.url?.absoluteString ?? "?")")
    }
    if http.statusCode == 401 {
      let header = try await authorization(response: http, actions: actions)
      request.setValue(header, forHTTPHeaderField: "Authorization")
      (data, response) = try await session.data(for: request)
      guard let retried = response as? HTTPURLResponse else {
        throw RegistryError.invalidManifest("non-HTTP response on retry")
      }
      http = retried
    }
    return (data, http)
  }

  private func authorizedDownload(
    _ request: URLRequest, actions: String = "pull"
  ) async throws -> (URL, HTTPURLResponse) {
    var request = request
    applyAuthorization(&request)
    var (fileURL, response) = try await session.download(for: request)
    guard var http = response as? HTTPURLResponse else {
      throw RegistryError.invalidManifest("non-HTTP response from \(request.url?.absoluteString ?? "?")")
    }
    if http.statusCode == 401 {
      let header = try await authorization(response: http, actions: actions)
      request.setValue(header, forHTTPHeaderField: "Authorization")
      (fileURL, response) = try await session.download(for: request)
      guard let retried = response as? HTTPURLResponse else {
        throw RegistryError.invalidManifest("non-HTTP response on retry")
      }
      http = retried
    }
    return (fileURL, http)
  }

  /// Turns a 401 challenge into an Authorization header value and caches it.
  private func authorization(response: HTTPURLResponse, actions: String) async throws -> String {
    let header = response.value(forHTTPHeaderField: "WWW-Authenticate") ?? ""
    guard let challenge = AuthChallenge.parse(header) else {
      throw RegistryError.invalidAuthChallenge(header)
    }
    switch challenge.scheme.lowercased() {
    case "bearer":
      let fresh = try await fetchToken(challenge, actions: actions)
      token = fresh
      return "Bearer \(fresh)"
    case "basic":
      guard let credentials else {
        throw RegistryError.authentication("registry requires credentials")
      }
      basicHeader = credentials.basicHeader
      return credentials.basicHeader
    default:
      throw RegistryError.invalidAuthChallenge(header)
    }
  }

  private func fetchToken(_ challenge: AuthChallenge, actions: String = "pull") async throws -> String {
    guard let realm = challenge.parameters["realm"], var components = URLComponents(string: realm) else {
      throw RegistryError.authentication("challenge has no usable realm")
    }
    var items: [URLQueryItem] = []
    if let service = challenge.parameters["service"] {
      items.append(URLQueryItem(name: "service", value: service))
    }
    let scope = challenge.parameters["scope"]
      ?? "repository:\(reference.repository):\(actions)"
    items.append(URLQueryItem(name: "scope", value: scope))
    if let username = credentials?.username {
      items.append(URLQueryItem(name: "account", value: username))
    }
    components.queryItems = (components.queryItems ?? []) + items
    guard let url = components.url else {
      throw RegistryError.authentication("could not build token URL from \(realm)")
    }

    var request = URLRequest(url: url)
    if let credentials {
      request.setValue(credentials.basicHeader, forHTTPHeaderField: "Authorization")
    }
    let (data, response) = try await session.data(for: request)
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

  // MARK: - Push

  public func blobExists(_ digest: Digest) async throws -> Bool {
    let url = URL(string:
      "\(scheme)://\(reference.apiHost)/v2/\(reference.repository)/blobs/\(digest.string)")!
    var request = URLRequest(url: url)
    request.httpMethod = "HEAD"
    let (_, http) = try await authorizedData(request, actions: "pull,push")
    switch http.statusCode {
    case 200: return true
    case 404: return false
    default:
      throw RegistryError.unsupportedHTTP(status: http.statusCode, body: "")
    }
  }

  /// Uploads a blob. Monolithic first (the fast path registries usually take),
  /// falling back to a chunked upload when the registry rejects it. Returns true
  /// when bytes were sent, false when the blob was already present.
  ///
  /// `PACA_UPLOAD_CHUNK_SIZE` overrides the chunk size (used by the tests).
  @discardableResult
  public func uploadBlob(_ digest: Digest, data: Data) async throws -> Bool {
    if try await blobExists(digest) { return false }
    let start = try await beginUpload()
    do {
      try await monolithicUpload(digest: digest, data: data, start: start)
      return true
    } catch RegistryError.unsupportedHTTP(let status, _)
      where [400, 404, 405, 413, 415, 501].contains(status) {
      // Some registries implement only the chunked flow.
      try? await discardUpload(start)
      let fresh = try await beginUpload()
      try await chunkedUpload(
        digest: digest, data: data, start: fresh,
        chunkSize: Self.uploadChunkSize)
      return true
    }
  }

  static var uploadChunkSize: Int {
    if let raw = ProcessInfo.processInfo.environment["PACA_UPLOAD_CHUNK_SIZE"],
       let size = Int(raw), size > 0 {
      return size
    }
    return 8 << 20
  }

  private func beginUpload() async throws -> URL {
    guard let start = URL(string:
      "\(scheme)://\(reference.apiHost)/v2/\(reference.repository)/blobs/uploads/") else {
      throw RegistryError.invalidManifest("bad upload URL")
    }
    var post = URLRequest(url: start)
    post.httpMethod = "POST"
    post.setValue("0", forHTTPHeaderField: "Content-Length")
    let (body, http) = try await authorizedData(post, actions: "pull,push")
    guard http.statusCode == 202 else {
      throw RegistryError.unsupportedHTTP(
        status: http.statusCode, body: String(data: body, encoding: .utf8) ?? "")
    }
    guard let location = http.value(forHTTPHeaderField: "Location"),
          let uploadURL = URL(string: location, relativeTo: start)?.absoluteURL else {
      throw RegistryError.invalidManifest("upload response has no Location")
    }
    return uploadURL
  }

  private func discardUpload(_ url: URL) async throws {
    var request = URLRequest(url: url)
    request.httpMethod = "DELETE"
    _ = try await authorizedData(request, actions: "pull,push")
  }

  private func finishUpload(_ digest: Digest, uploadURL: URL, data: Data) async throws {
    var components = URLComponents(url: uploadURL, resolvingAgainstBaseURL: true)
    var queryItems = components?.queryItems ?? []
    queryItems.append(URLQueryItem(name: "digest", value: digest.string))
    components?.queryItems = queryItems
    guard let putURL = components?.url else {
      throw RegistryError.invalidManifest("could not build upload PUT URL")
    }
    var put = URLRequest(url: putURL)
    put.httpMethod = "PUT"
    put.setValue("application/octet-stream", forHTTPHeaderField: "Content-Type")
    put.httpBody = data
    let (body, http) = try await authorizedData(put, actions: "pull,push")
    guard http.statusCode == 201 else {
      throw RegistryError.unsupportedHTTP(
        status: http.statusCode, body: String(data: body, encoding: .utf8) ?? "")
    }
  }

  private func monolithicUpload(digest: Digest, data: Data, start: URL) async throws {
    try await finishUpload(digest, uploadURL: start, data: data)
  }

  private func chunkedUpload(
    digest: Digest, data: Data, start: URL, chunkSize: Int
  ) async throws {
    var location = start
    var offset = 0
    while offset < data.count {
      let end = min(offset + chunkSize, data.count)
      var patch = URLRequest(url: location)
      patch.httpMethod = "PATCH"
      patch.setValue("application/octet-stream", forHTTPHeaderField: "Content-Type")
      patch.setValue("\(offset)-\(end - 1)", forHTTPHeaderField: "Content-Range")
      patch.httpBody = data.subdata(in: offset..<end)
      let (body, http) = try await authorizedData(patch, actions: "pull,push")
      guard http.statusCode == 202 || http.statusCode == 201 else {
        throw RegistryError.unsupportedHTTP(
          status: http.statusCode, body: String(data: body, encoding: .utf8) ?? "")
      }
      if let next = http.value(forHTTPHeaderField: "Location"),
         let resolved = URL(string: next, relativeTo: location)?.absoluteURL {
        location = resolved
      }
      offset = end
    }
    try await finishUpload(digest, uploadURL: location, data: Data())
  }

  /// Writes a manifest by tag or by digest and verifies the registry's echo of
  /// its digest when present.
  public func putManifest(
    _ bytes: Data, reference name: String, mediaType: String
  ) async throws -> Digest {
    let digest = Digest.sha256(bytes)
    let url = URL(string:
      "\(scheme)://\(reference.apiHost)/v2/\(reference.repository)/manifests/\(name)")!
    var request = URLRequest(url: url)
    request.httpMethod = "PUT"
    request.setValue(mediaType, forHTTPHeaderField: "Content-Type")
    request.httpBody = bytes
    let (body, http) = try await authorizedData(request, actions: "pull,push")
    guard http.statusCode == 201 || http.statusCode == 200 else {
      throw RegistryError.unsupportedHTTP(
        status: http.statusCode,
        body: String(data: body, encoding: .utf8) ?? "")
    }
    if let echoed = http.value(forHTTPHeaderField: "Docker-Content-Digest"),
       let expected = Digest(string: echoed), expected != digest {
      throw DigestError.mismatch(expected: expected, actual: digest)
    }
    return digest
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
