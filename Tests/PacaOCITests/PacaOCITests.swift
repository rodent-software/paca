import XCTest

@testable import PacaOCI

final class ReferenceTests: XCTestCase {
  func testFullReference() throws {
    let reference = try Reference.parse("ghcr.io/cirruslabs/macos-tahoe-base:latest")
    XCTAssertEqual(reference.registry, "ghcr.io")
    XCTAssertEqual(reference.repository, "cirruslabs/macos-tahoe-base")
    XCTAssertEqual(reference.tag, "latest")
    XCTAssertNil(reference.digest)
    XCTAssertEqual(reference.apiHost, "ghcr.io")
    XCTAssertEqual(reference.description, "ghcr.io/cirruslabs/macos-tahoe-base:latest")
  }

  func testBareNameIsDockerHubLibrary() throws {
    let reference = try Reference.parse("ubuntu")
    XCTAssertEqual(reference.registry, "docker.io")
    XCTAssertEqual(reference.repository, "library/ubuntu")
    XCTAssertNil(reference.tag)
    XCTAssertEqual(reference.apiHost, "registry-1.docker.io")
    XCTAssertEqual(reference.referenceOrTag, "latest")
    XCTAssertEqual(reference.description, "docker.io/library/ubuntu")
  }

  func testDockerHubNamespace() throws {
    let reference = try Reference.parse("docker.io/library/ubuntu:24.04")
    XCTAssertEqual(reference.registry, "docker.io")
    XCTAssertEqual(reference.repository, "library/ubuntu")
    XCTAssertEqual(reference.tag, "24.04")
  }

  func testRegistryWithPort() throws {
    let reference = try Reference.parse("localhost:5000/team/image")
    XCTAssertEqual(reference.registry, "localhost:5000")
    XCTAssertEqual(reference.repository, "team/image")
    XCTAssertNil(reference.tag)
  }

  func testDigestReference() throws {
    let hex = String(repeating: "a", count: 64)
    let reference = try Reference.parse("ghcr.io/foo/bar@sha256:\(hex)")
    XCTAssertEqual(reference.registry, "ghcr.io")
    XCTAssertEqual(reference.repository, "foo/bar")
    XCTAssertNil(reference.tag)
    XCTAssertEqual(reference.digest?.hex, hex)
    XCTAssertEqual(reference.referenceOrTag, "sha256:\(hex)")
  }

  func testTagAndDigest() throws {
    let hex = String(repeating: "b", count: 64)
    let reference = try Reference.parse("ghcr.io/foo/bar:v1@sha256:\(hex)")
    XCTAssertEqual(reference.tag, "v1")
    XCTAssertEqual(reference.digest?.hex, hex)
  }

  func testInvalidReferences() {
    for input in [
      "",
      "https://ghcr.io/foo/bar:latest",
      "ghcr.io/foo/bar:bad tag",
      "@sha256:\(String(repeating: "a", count: 64))",
      "ghcr.io/foo/bar@sha256:short",
      "ghcr.io/foo/bar@md5:\(String(repeating: "a", count: 32))",
      "ghcr.io",
    ] {
      XCTAssertThrowsError(try Reference.parse(input), "should reject \(input)")
    }
  }

  func testTrailingSlashIsTrimmed() throws {
    let reference = try Reference.parse("ghcr.io/foo/bar/")
    XCTAssertEqual(reference.repository, "foo/bar")
  }
}

final class DigestTests: XCTestCase {
  func testKnownSha256() {
    let digest = Digest.sha256(Data("hello".utf8))
    XCTAssertEqual(
      digest.string, "sha256:2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824")
    XCTAssertTrue(digest.matches(Data("hello".utf8)))
    XCTAssertFalse(digest.matches(Data("hellp".utf8)))
  }

  func testParse() {
    let hex = String(repeating: "0", count: 64)
    XCTAssertEqual(Digest(string: "sha256:\(hex)")?.string, "sha256:\(hex)")
    XCTAssertEqual(Digest(string: "SHA256:\(hex)")?.string, "sha256:\(hex)")
    XCTAssertNil(Digest(string: "sha256:\(String(repeating: "g", count: 64))"))
    XCTAssertNil(Digest(string: "sha512:\(hex)"))
    XCTAssertNil(Digest(string: hex))
  }
}

final class AuthChallengeTests: XCTestCase {
  func testBearerChallenge() throws {
    let header = """
      Bearer realm="https://ghcr.io/token",service="ghcr.io",\
      scope="repository:cirruslabs/macos-tahoe-base:pull"
      """
    let challenge = try XCTUnwrap(AuthChallenge.parse(header))
    XCTAssertEqual(challenge.scheme, "Bearer")
    XCTAssertEqual(challenge.parameters["realm"], "https://ghcr.io/token")
    XCTAssertEqual(challenge.parameters["service"], "ghcr.io")
    XCTAssertEqual(
      challenge.parameters["scope"], "repository:cirruslabs/macos-tahoe-base:pull")
  }

  func testSchemeOnly() throws {
    let challenge = try XCTUnwrap(AuthChallenge.parse("Basic"))
    XCTAssertEqual(challenge.scheme, "Basic")
    XCTAssertTrue(challenge.parameters.isEmpty)
  }

  func testSpacingAndEmptyHeader() {
    XCTAssertNil(AuthChallenge.parse(""))
    let challenge = AuthChallenge.parse("Bearer   realm=\"https://auth.docker.io/token\", service=\"registry.docker.io\"")
    XCTAssertEqual(challenge?.parameters["realm"], "https://auth.docker.io/token")
    XCTAssertEqual(challenge?.parameters["service"], "registry.docker.io")
  }
}

final class ContentStoreTests: XCTestCase {
  var root: URL!

  override func setUpWithError() throws {
    root = FileManager.default.temporaryDirectory
      .appendingPathComponent("paca-store-test-\(UUID().uuidString)", isDirectory: true)
  }

  override func tearDownWithError() throws {
    try? FileManager.default.removeItem(at: root)
  }

  func testPutGetRoundtrip() throws {
    let store = try ContentStore(root: root)
    let payload = Data("manifest bytes".utf8)
    let digest = try store.put(payload)
    XCTAssertTrue(store.contains(digest))
    XCTAssertEqual(try store.data(digest), payload)
    XCTAssertEqual(
      store.path(for: digest).lastPathComponent, digest.hex)
    XCTAssertEqual(
      store.path(for: digest).deletingLastPathComponent().lastPathComponent, "sha256")
  }

  func testDeduplicates() throws {
    let store = try ContentStore(root: root)
    let payload = Data("same".utf8)
    let first = try store.put(payload)
    let second = try store.put(payload)
    XCTAssertEqual(first, second)
    XCTAssertEqual(try store.allDigests().count, 1)
    XCTAssertEqual(try store.totalBytes(), UInt64(payload.count))
  }

  func testLayoutMarkerExists() throws {
    _ = try ContentStore(root: root)
    let layout = root.appendingPathComponent("oci-layout")
    let contents = try String(contentsOf: layout, encoding: .utf8)
    XCTAssertTrue(contents.contains("imageLayoutVersion"))
  }

  func testExpectedDigestMismatchThrows() throws {
    let store = try ContentStore(root: root)
    let wrong = Digest.sha256(Data("other".utf8))
    XCTAssertThrowsError(try store.put(Data("payload".utf8), expecting: wrong))
    XCTAssertFalse(store.contains(wrong))
  }
}

final class ManifestSelectionTests: XCTestCase {
  func testSelectsDarwinArm64() throws {
    let json = """
      {
        "schemaVersion": 2,
        "manifests": [
          {
            "mediaType": "application/vnd.oci.image.manifest.v1+json",
            "digest": "sha256:\(String(repeating: "1", count: 64))",
            "size": 10,
            "platform": {"architecture": "amd64", "os": "linux"}
          },
          {
            "mediaType": "application/vnd.oci.image.manifest.v1+json",
            "digest": "sha256:\(String(repeating: "2", count: 64))",
            "size": 20,
            "platform": {"architecture": "arm64", "os": "darwin"}
          }
        ]
      }
      """
    let index = try JSONDecoder().decode(ManifestIndex.self, from: Data(json.utf8))
    let selected = try RegistryClient.selectMacOS(index, reference: "test/image:latest")
    XCTAssertEqual(selected.digest, "sha256:\(String(repeating: "2", count: 64))")
    XCTAssertEqual(selected.platform?.os, "darwin")
  }

  func testRejectsLinuxOnlyIndex() throws {
    let json = """
      {
        "schemaVersion": 2,
        "manifests": [
          {
            "mediaType": "application/vnd.oci.image.manifest.v1+json",
            "digest": "sha256:\(String(repeating: "3", count: 64))",
            "size": 10,
            "platform": {"architecture": "arm64", "os": "linux"}
          }
        ]
      }
      """
    let index = try JSONDecoder().decode(ManifestIndex.self, from: Data(json.utf8))
    XCTAssertThrowsError(try RegistryClient.selectMacOS(index, reference: "test/image:latest")) {
      guard case RegistryError.noMatchingPlatform(_, let available) = $0 else {
        return XCTFail("unexpected error \($0)")
      }
      XCTAssertEqual(available, ["linux/arm64"])
    }
  }
}

final class RegistryAuthTests: XCTestCase {
  func testDockerConfigAuthsAndAliases() throws {
    let encoded = Data("user:secret".utf8).base64EncodedString()
    let config: [String: Any] = [
      "auths": [
        "https://ghcr.io": ["auth": encoded],
        "https://index.docker.io/v1/": ["auth": encoded],
      ],
    ]
    let data = try JSONSerialization.data(withJSONObject: config)
    let parsed = RegistryCredentials.parseDockerConfig(data)
    XCTAssertEqual(parsed["ghcr.io"]?.username, "user")
    XCTAssertEqual(parsed["ghcr.io"]?.password, "secret")
    XCTAssertEqual(parsed["docker.io"]?.username, "user")
    XCTAssertEqual(parsed["index.docker.io"]?.password, "secret")
  }

  func testBasicHeader() {
    let credentials = RegistryCredentials(username: "a", password: "b")
    XCTAssertEqual(
      credentials.basicHeader, "Basic " + Data("a:b".utf8).base64EncodedString())
  }

  func testIncompleteFlagsAreRejected() {
    XCTAssertThrowsError(
      try RegistryCredentials.load(registry: "ghcr.io", username: "only"))
  }

  func testExplicitCredentialsWin() throws {
    let credentials = try RegistryCredentials.load(
      registry: "ghcr.io", username: "u", password: "p",
      environment: ["PACA_REGISTRY_USERNAME": "other",
                    "PACA_REGISTRY_PASSWORD": "other"])
    XCTAssertEqual(credentials?.username, "u")
    XCTAssertEqual(credentials?.password, "p")
  }

  func testSchemeForLoopbackAndHostedRegistries() throws {
    let local = try RegistryClient(
      reference: Reference.parse("127.0.0.1:5000/a/b:tag"))
    XCTAssertEqual(local.scheme, "http")
    let hosted = try RegistryClient(
      reference: Reference.parse("ghcr.io/a/b:tag"))
    XCTAssertEqual(hosted.scheme, "https")
    XCTAssertEqual(
      RegistryClient.insecureHosts(environment: ["PACA_INSECURE_REGISTRY": "a.test, b.test"]),
      ["a.test", "b.test"])
  }
}

final class CredentialHelperTests: XCTestCase {
  func makeHelperEnvironment(config: [String: Any], script: String) throws -> [String: String] {
    let root = FileManager.default.temporaryDirectory
      .appendingPathComponent("paca-cred-\(UUID().uuidString)", isDirectory: true)
    let bin = root.appendingPathComponent("bin", isDirectory: true)
    let configDirectory = root.appendingPathComponent("config", isDirectory: true)
    try FileManager.default.createDirectory(at: bin, withIntermediateDirectories: true)
    try FileManager.default.createDirectory(at: configDirectory, withIntermediateDirectories: true)
    let helper = bin.appendingPathComponent("docker-credential-fake")
    try script.write(to: helper, atomically: true, encoding: .utf8)
    try FileManager.default.setAttributes(
      [.posixPermissions: 0o755], ofItemAtPath: helper.path)
    try JSONSerialization.data(withJSONObject: config)
      .write(to: configDirectory.appendingPathComponent("config.json"))
    addTeardownBlock { try? FileManager.default.removeItem(at: root) }
    return ["DOCKER_CONFIG": configDirectory.path, "PATH": bin.path]
  }

  func testCredHelpersAreExecuted() throws {
    let environment = try makeHelperEnvironment(
      config: ["credHelpers": ["ghcr.io": "fake"]],
      script: """
        #!/bin/sh
        read server
        echo '{"Username":"helper","Secret":"s3cret"}'
        """)
    let credentials = try RegistryCredentials.load(
      registry: "ghcr.io", environment: environment)
    XCTAssertEqual(credentials?.username, "helper")
    XCTAssertEqual(credentials?.password, "s3cret")
  }

  func testCredsStoreIsUsed() throws {
    let environment = try makeHelperEnvironment(
      config: ["credsStore": "fake"],
      script: """
        #!/bin/sh
        read server
        echo '{"Username":"store","Secret":"pw"}'
        """)
    let credentials = try RegistryCredentials.load(
      registry: "example.test", environment: environment)
    XCTAssertEqual(credentials?.username, "store")
  }

  func testMissingHelperFallsBackToAuths() throws {
    let encoded = Data("static:pw".utf8).base64EncodedString()
    let environment = try makeHelperEnvironment(
      config: [
        "credsStore": "does-not-exist",
        "auths": ["ghcr.io": ["auth": encoded]],
      ],
      script: "#!/bin/sh\nexit 1\n")
    let credentials = try RegistryCredentials.load(
      registry: "ghcr.io", environment: environment)
    XCTAssertEqual(credentials?.username, "static")
    XCTAssertEqual(credentials?.password, "pw")
  }
}

final class LocalImagesTests: XCTestCase {
  func testReferencedDigestsComeFromManifests() throws {
    let home = FileManager.default.temporaryDirectory
      .appendingPathComponent("paca-home-\(UUID().uuidString)", isDirectory: true)
    let image = home.appendingPathComponent("vms/one", isDirectory: true)
    try FileManager.default.createDirectory(at: image, withIntermediateDirectories: true)
    let config = "sha256:" + String(repeating: "a", count: 64)
    let layer = "sha256:" + String(repeating: "b", count: 64)
    let manifest: [String: Any] = [
      "schemaVersion": 2,
      "mediaType": "application/vnd.oci.image.manifest.v1+json",
      "config": ["mediaType": "application/vnd.oci.image.config.v1+json",
                 "digest": config, "size": 1],
      "layers": [["mediaType": "application/vnd.oci.image.layer.v1.tar",
                  "digest": layer, "size": 1]],
    ]
    let data = try JSONSerialization.data(withJSONObject: manifest)
    try data.write(to: image.appendingPathComponent("manifest.json"))
    try FileManager.default.createDirectory(
      at: home.appendingPathComponent("vms/two"), withIntermediateDirectories: true)
    defer { try? FileManager.default.removeItem(at: home) }

    XCTAssertEqual(LocalImages.names(home: home), ["one", "two"])
    let referenced = LocalImages.referencedDigests(home: home)
    XCTAssertTrue(referenced.contains(Digest.sha256(data)))
    XCTAssertTrue(referenced.contains(Digest(string: config)!))
    XCTAssertTrue(referenced.contains(Digest(string: layer)!))
    XCTAssertEqual(referenced.count, 3)
  }
}

final class DockerHubShorthandTests: XCTestCase {
  func testBareRepositoryWithTagUsesDockerHubLibrary() throws {
    let reference = try Reference.parse("alpine:3.22")
    XCTAssertEqual(reference.registry, "docker.io")
    XCTAssertEqual(reference.repository, "library/alpine")
    XCTAssertEqual(reference.tag, "3.22")
  }

  func testHostLikeNameWithoutPathStillFails() {
    XCTAssertThrowsError(try Reference.parse("example.com"))
  }
}
