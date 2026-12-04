import Foundation
import PacaSupport

public struct BenchRow: Codable {
  public var runID: String
  public var metric: String
  public var driver: String
  public var workload: String
  public var unit: String
  public var summary: Summary
  public var note: String
}

public struct SampleRow: Codable {
  public var runID: String
  public var metric: String
  public var driver: String
  public var workload: String
  public var index: Int
  public var value: Double
  public var unit: String
}

public struct RunManifest: Codable {
  public var runID: String
  public var startedAt: String
  public var machine: Machine
  public var guestImage: String
  public var guestOS: String
  public var arguments: [String]
  public var notes: [String]
}

/// Collects benchmark rows and writes them as committed CSV plus a readable
/// table. Logs and other non-tabular artifacts go to the same directory and are
/// deliberately small; `raw/` is gitignored.
public final class Recorder {
  public let runID: String
  public let directory: URL
  public let machine: Machine
  public let guestImage: String
  public let startedAt: String
  public let arguments: [String]

  /// Guest build detected on the first boot of a run, recorded in run.json.
  public var guestOS: String = ""

  private var rows: [BenchRow] = []
  private var samples: [SampleRow] = []
  private var notes: [String] = []

  public init(
    runID: String? = nil,
    machine: Machine = .current(),
    guestImage: String,
    arguments: [String] = CommandLine.arguments
  ) throws {
    let stamp = ISO8601DateFormatter.paca.string(from: Date())
    let id = runID ?? Self.defaultRunID(stamp: stamp)
    self.runID = id
    self.machine = machine
    self.guestImage = guestImage
    self.startedAt = stamp
    self.arguments = arguments
    let root = URL(fileURLWithPath: "bench/runs", isDirectory: true)
    self.directory = root.appendingPathComponent(id, isDirectory: true)
    try FileManager.default.createDirectory(
      at: directory.appendingPathComponent("raw", isDirectory: true),
      withIntermediateDirectories: true
    )
  }

  static func defaultRunID(stamp: String) -> String {
    stamp.replacingOccurrences(of: ":", with: "")
      .replacingOccurrences(of: "-", with: "")
      .replacingOccurrences(of: "T", with: "-")
      .replacingOccurrences(of: "Z", with: "")
  }

  public var rawDirectory: URL { directory.appendingPathComponent("raw", isDirectory: true) }

  public func note(_ text: String) {
    notes.append(text)
  }

  public func record(
    metric: String,
    driver: String,
    workload: String = "-",
    samples values: [Double],
    unit: String,
    note: String = ""
  ) {
    guard !values.isEmpty else {
      self.note("not measured: \(metric) (\(note))")
      return
    }
    let summary = Summary(values)
    rows.append(
      BenchRow(
        runID: runID, metric: metric, driver: driver, workload: workload,
        unit: unit, summary: summary, note: note))
    for (index, value) in values.enumerated() {
      samples.append(
        SampleRow(
          runID: runID, metric: metric, driver: driver, workload: workload,
          index: index, value: value, unit: unit))
    }
  }

  public func recordSingle(
    metric: String, driver: String, workload: String = "-", value: Double,
    unit: String, note: String = ""
  ) {
    record(metric: metric, driver: driver, workload: workload, samples: [value],
           unit: unit, note: note)
  }

  public func flush() throws {
    let resultsURL = directory.appendingPathComponent("results.csv")
    try CSV.rows(rows, machine: machine, guestImage: guestImage, startedAt: startedAt)
      .write(to: resultsURL, atomically: true, encoding: .utf8)
    try CSV.samples(samples).write(
      to: directory.appendingPathComponent("samples.csv"), atomically: true, encoding: .utf8)
    try JSONWriter.write(machine, to: directory.appendingPathComponent("machine.json"))
    try JSONWriter.write(
      RunManifest(
        runID: runID, startedAt: startedAt, machine: machine, guestImage: guestImage,
        guestOS: guestOS, arguments: arguments, notes: notes),
      to: directory.appendingPathComponent("run.json"))
    try table().write(
      to: directory.appendingPathComponent("README.md"), atomically: true, encoding: .utf8)
  }

  public func table() -> String {
    var out = "# Baseline run \(runID)\n\n"
    out += "Machine: \(machine.model), \(machine.chip), \(machine.cores) cores, "
    out += "\(machine.memoryGiB) GiB, macOS \(machine.macOSVersion) (\(machine.macOSBuild)).\n\n"
    out += "Guest: \(guestImage)\n\n"
    out += "Harness: \(machine.harnessRevision), tart \(machine.tartVersion).\n\n"
    out += "| metric | driver | workload | unit | n | p50 | p95 | min | max |\n"
    out += "|---|---|---|---|---:|---:|---:|---:|---:|\n"
    for row in rows {
      out += "| \(row.metric) | \(row.driver) | \(row.workload) | \(row.unit) | \(row.summary.n) "
      out += "| \(Format.number(row.summary.p50)) | \(Format.number(row.summary.p95)) "
      out += "| \(Format.number(row.summary.min)) | \(Format.number(row.summary.max)) |\n"
    }
    if !notes.isEmpty {
      out += "\n## Notes\n\n"
      for note in notes { out += "- \(note)\n" }
    }
    return out
  }
}

public enum CSV {
  static let resultHeader = [
    "run_id", "metric", "driver", "workload", "unit", "n", "p50", "p95", "min", "max",
    "machine_id", "chip", "cores", "ram_gib", "macos_version", "macos_build",
    "guest_image", "tart_version", "harness_rev", "started_at", "note",
  ]

  static func rows(
    _ rows: [BenchRow], machine: Machine, guestImage: String, startedAt: String
  ) -> String {
    var out = header(resultHeader)
    for row in rows {
      out += line([
        row.runID, row.metric, row.driver, row.workload, row.unit,
        String(row.summary.n),
        Format.number(row.summary.p50), Format.number(row.summary.p95),
        Format.number(row.summary.min), Format.number(row.summary.max),
        machine.model, machine.chip, String(machine.cores), String(machine.memoryGiB),
        machine.macOSVersion, machine.macOSBuild, guestImage, machine.tartVersion,
        machine.harnessRevision, startedAt, row.note,
      ])
    }
    return out
  }

  static func samples(_ rows: [SampleRow]) -> String {
    var out = header(["run_id", "metric", "driver", "workload", "index", "value", "unit"])
    for row in rows {
      out += line([
        row.runID, row.metric, row.driver, row.workload, String(row.index),
        String(format: "%.6f", row.value), row.unit,
      ])
    }
    return out
  }

  static func header(_ fields: [String]) -> String {
    fields.map(escape).joined(separator: ",") + "\n"
  }

  static func line(_ fields: [String]) -> String {
    fields.map(escape).joined(separator: ",") + "\n"
  }

  static func escape(_ field: String) -> String {
    let needsQuotes = field.contains(",") || field.contains("\"") || field.contains("\n")
    guard needsQuotes else { return field }
    return "\"" + field.replacingOccurrences(of: "\"", with: "\"\"") + "\""
  }
}

public enum Format {
  public static func number(_ value: Double) -> String {
    if value == 0 { return "0" }
    let magnitude = abs(value)
    if magnitude >= 1000 { return String(format: "%.0f", value) }
    if magnitude >= 10 { return String(format: "%.2f", value) }
    if magnitude >= 1 { return String(format: "%.3f", value) }
    if magnitude >= 0.001 { return String(format: "%.4f", value) }
    return String(format: "%.6f", value)
  }

  public static func bytes(_ value: Double) -> String {
    let units = ["B", "KiB", "MiB", "GiB", "TiB"]
    var remaining = value
    var index = 0
    while abs(remaining) >= 1024 && index < units.count - 1 {
      remaining /= 1024
      index += 1
    }
    return String(format: "%.1f %@", remaining, units[index])
  }
}

extension ISO8601DateFormatter {
  static let paca: ISO8601DateFormatter = {
    let formatter = ISO8601DateFormatter()
    formatter.formatOptions = [.withInternetDateTime]
    return formatter
  }()
}
