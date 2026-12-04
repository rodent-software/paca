import Foundation

public struct Summary: Codable {
  public let n: Int
  public let p50: Double
  public let p95: Double
  public let min: Double
  public let max: Double

  public init(_ values: [Double]) {
    precondition(!values.isEmpty, "cannot summarize an empty sample")
    let sorted = values.sorted()
    n = sorted.count
    p50 = Self.quantile(sorted, 0.50)
    p95 = Self.quantile(sorted, 0.95)
    min = sorted.first!
    max = sorted.last!
  }

  /// Linear-interpolated quantile over an ascending array.
  static func quantile(_ sorted: [Double], _ q: Double) -> Double {
    guard sorted.count > 1 else { return sorted[0] }
    let position = q * Double(sorted.count - 1)
    let lower = Int(position.rounded(.down))
    let upper = Swift.min(lower + 1, sorted.count - 1)
    let fraction = position - Double(lower)
    return sorted[lower] + fraction * (sorted[upper] - sorted[lower])
  }
}

public struct Samples {
  public private(set) var values: [Double] = []
  public let unit: String
  public init(unit: String) { self.unit = unit }
  public mutating func append(_ value: Double) { values.append(value) }
  public var summary: Summary? { values.isEmpty ? nil : Summary(values) }
}
