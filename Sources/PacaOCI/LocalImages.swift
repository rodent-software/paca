import Foundation

/// Local image directories under `<home>/vms` and the blobs their manifests
/// reference. `image prune` keeps exactly this set.
public enum LocalImages {
  public static func names(home: URL = PacaHome.root) -> [String] {
    let vms = home.appendingPathComponent("vms", isDirectory: true)
    let entries = (try? FileManager.default.contentsOfDirectory(
      at: vms, includingPropertiesForKeys: [.isDirectoryKey])) ?? []
    return entries.compactMap { entry in
      guard (try? entry.resourceValues(forKeys: [.isDirectoryKey]).isDirectory) == true else {
        return nil
      }
      return entry.lastPathComponent
    }.sorted()
  }

  public static func directory(for name: String, home: URL = PacaHome.root) -> URL {
    home.appendingPathComponent("vms", isDirectory: true)
      .appendingPathComponent(name, isDirectory: true)
  }

  /// Digests referenced by every local `manifest.json`: the manifest itself,
  /// its config and its layers. Corrupt or missing manifests are skipped.
  public static func referencedDigests(home: URL = PacaHome.root) -> Set<Digest> {
    var result: Set<Digest> = []
    for name in names(home: home) {
      let manifestURL = directory(for: name, home: home)
        .appendingPathComponent("manifest.json")
      guard let data = try? Data(contentsOf: manifestURL) else { continue }
      result.insert(Digest.sha256(data))
      guard let manifest = try? JSONDecoder().decode(ImageManifest.self, from: data) else {
        continue
      }
      if let config = manifest.config, let digest = Digest(string: config.digest) {
        result.insert(digest)
      }
      for layer in manifest.layers ?? [] {
        if let digest = Digest(string: layer.digest) { result.insert(digest) }
      }
    }
    return result
  }
}
