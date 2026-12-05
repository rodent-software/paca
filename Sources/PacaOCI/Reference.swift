import Foundation

/// A parsed OCI image reference: `[registry/]repository[:tag][@digest]`.
public struct Reference: Equatable, CustomStringConvertible, Sendable {
  public var registry: String
  public var repository: String
  public var tag: String?
  public var digest: Digest?

  public init(registry: String, repository: String, tag: String? = nil, digest: Digest? = nil) {
    self.registry = registry
    self.repository = repository
    self.tag = tag
    self.digest = digest
  }

  /// The host to talk to. Docker Hub's API lives on registry-1.docker.io.
  public var apiHost: String {
    registry == "docker.io" ? "registry-1.docker.io" : registry
  }

  public var referenceOrTag: String {
    digest?.string ?? tag ?? "latest"
  }

  public var description: String {
    var result = "\(registry)/\(repository)"
    if let tag { result += ":\(tag)" }
    if let digest { result += "@\(digest.string)" }
    return result
  }

  public static func parse(_ input: String) throws -> Reference {
    var text = input.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !text.isEmpty else { throw ReferenceError.empty }
    if text.contains("://") {
      throw ReferenceError.invalid("references must not carry a URL scheme: \(input)")
    }
    if text.hasSuffix("/") { text.removeLast() }

    var digest: Digest?
    if let at = text.lastIndex(of: "@") {
      let digestText = String(text[text.index(after: at)...])
      guard let parsed = Digest(string: digestText) else {
        throw ReferenceError.invalid("invalid digest in \(input): \(digestText)")
      }
      digest = parsed
      text = String(text[..<at])
    }

    var registry = "docker.io"
    var remainder = text
    if let slash = text.firstIndex(of: "/") {
      let first = String(text[..<slash])
      // A registry host is the first component when it looks like one, or is
      // localhost. Otherwise the first component is a Docker Hub namespace.
      if first == "localhost" || first.contains(".") || first.contains(":") {
        registry = first
        remainder = String(text[text.index(after: slash)...])
      }
    } else if text.contains(".") && !text.contains("/") && !text.contains(":") {
      // "example.com" with no path is not a repository. A colon means a tag
      // ("alpine:3.22"), which is a repository even when the tag has a dot.
      throw ReferenceError.invalid("missing repository in \(input)")
    }

    var tag: String?
    if let colon = remainder.lastIndex(of: ":") {
      let candidate = String(remainder[remainder.index(after: colon)...])
      let before = String(remainder[..<colon])
      if !candidate.contains("/") && !before.contains("@") {
        guard isValidTag(candidate) else {
          throw ReferenceError.invalid("invalid tag in \(input): \(candidate)")
        }
        tag = candidate
        remainder = before
      }
    }

    guard !remainder.isEmpty else { throw ReferenceError.invalid("missing repository in \(input)") }
    if registry == "docker.io" && !remainder.contains("/") {
      remainder = "library/\(remainder)"
    }
    for component in remainder.split(separator: "/") {
      guard !component.isEmpty else {
        throw ReferenceError.invalid("empty path component in \(input)")
      }
    }
    guard registryLooksValid(registry) else {
      throw ReferenceError.invalid("invalid registry in \(input): \(registry)")
    }
    return Reference(registry: registry, repository: remainder, tag: tag, digest: digest)
  }

  static func isValidTag(_ tag: String) -> Bool {
    guard let first = tag.first, first.isLetter || first.isNumber || first == "_" else {
      return false
    }
    guard tag.count <= 128 else { return false }
    let allowed = CharacterSet.alphanumerics.union(CharacterSet(charactersIn: "._-"))
    return tag.unicodeScalars.allSatisfy { allowed.contains($0) }
  }

  static func registryLooksValid(_ registry: String) -> Bool {
    guard !registry.hasPrefix("-") && !registry.hasSuffix("-") else { return false }
    let allowed = CharacterSet.alphanumerics.union(CharacterSet(charactersIn: ".-:_"))
    return !registry.isEmpty && registry.unicodeScalars.allSatisfy { allowed.contains($0) }
  }
}

public enum ImageNaming {
  /// A filesystem-safe local name derived from a reference.
  public static func defaultName(for reference: Reference) -> String {
    let last = reference.repository.split(separator: "/").last.map(String.init) ?? "image"
    let suffix = reference.tag
      ?? reference.digest.map { String($0.hex.prefix(12)) }
      ?? "latest"
    let allowed = Set("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-")
    return String("\(last)-\(suffix)".map { allowed.contains($0) ? $0 : "-" })
  }
}

public enum ReferenceError: Error, CustomStringConvertible {
  case empty
  case invalid(String)

  public var description: String {
    switch self {
    case .empty: return "empty image reference"
    case .invalid(let message): return message
    }
  }
}
