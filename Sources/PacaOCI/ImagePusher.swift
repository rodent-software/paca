import Foundation

public struct PushOutcome {
  public var digest: Digest
  public var uploaded: Int
  public var skipped: Int
  public var bytes: UInt64
}

/// Uploads a locally assembled image's blobs and manifest to a registry.
public enum ImagePusher {
  public static func push(
    manifestBytes: Data,
    manifest: ImageManifest,
    target: Reference,
    referenceName: String,
    store: ContentStore,
    remote: RegistryClient,
    hydrate: (@Sendable (Digest, Int) async throws -> Data)? = nil,
    log: (String) -> Void = { _ in }
  ) async throws -> PushOutcome {
    let digest = Digest.sha256(manifestBytes)
    if let pinned = target.digest, pinned != digest {
      throw DigestError.mismatch(expected: pinned, actual: digest)
    }

    var descriptors: [ImageManifest.Descriptor] = []
    if let config = manifest.config { descriptors.append(config) }
    descriptors.append(contentsOf: manifest.layers ?? [])

    var seen = Set<String>()
    var uploaded = 0
    var skipped = 0
    var bytes: UInt64 = 0
    for (index, descriptor) in descriptors.enumerated() {
      guard let blobDigest = Digest(string: descriptor.digest) else {
        throw RegistryError.invalidManifest("bad blob digest \(descriptor.digest)")
      }
      guard seen.insert(blobDigest.string).inserted else { continue }
      var data = try store.data(blobDigest)
      if data == nil, let hydrate {
        data = try await hydrate(blobDigest, descriptor.size)
      }
      guard let data else {
        throw RegistryError.invalidManifest(
          "blob \(blobDigest) is missing locally and cannot be hydrated")
      }
      guard blobDigest.matches(data) else {
        throw DigestError.mismatch(expected: blobDigest, actual: Digest.sha256(data))
      }
      try store.put(data, expecting: blobDigest)
      let sent = try await remote.uploadBlob(blobDigest, data: data)
      if sent { uploaded += 1; bytes += UInt64(data.count) } else { skipped += 1 }
      log("blob \(index + 1)/\(descriptors.count) \(blobDigest) "
        + (sent ? "uploaded" : "already present"))
    }

    let mediaType = manifest.mediaType ?? "application/vnd.oci.image.manifest.v1+json"
    let pushed = try await remote.putManifest(
      manifestBytes, reference: referenceName, mediaType: mediaType)
    return PushOutcome(
      digest: pushed, uploaded: uploaded, skipped: skipped, bytes: bytes)
  }
}
