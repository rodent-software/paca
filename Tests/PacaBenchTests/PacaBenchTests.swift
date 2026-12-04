import XCTest

@testable import PacaBench
@testable import PacaSupport

final class StatsTests: XCTestCase {
  func testQuantilesInterpolate() {
    let summary = Summary([1, 2, 3, 4, 5])
    XCTAssertEqual(summary.n, 5)
    XCTAssertEqual(summary.p50, 3, accuracy: 1e-9)
    XCTAssertEqual(summary.p95, 4.8, accuracy: 1e-9)
    XCTAssertEqual(summary.min, 1)
    XCTAssertEqual(summary.max, 5)
  }

  func testSingleSample() {
    let summary = Summary([42])
    XCTAssertEqual(summary.p50, 42)
    XCTAssertEqual(summary.p95, 42)
  }

  func testUnsortedInput() {
    let summary = Summary([5, 1, 3, 2, 4])
    XCTAssertEqual(summary.p50, 3, accuracy: 1e-9)
    XCTAssertEqual(summary.p95, 4.8, accuracy: 1e-9)
  }
}

final class ParsingTests: XCTestCase {
  func testGuestResidentPages() throws {
    let sampled = """
      Mach Virtual Memory Statistics: (page size of 16384 bytes)
      Pages free:                                    41423.
      Pages active:                                 100000.
      Pages inactive:                               200000.
      Pages speculative:                             50000.
      Pages wired down:                              25000.
      Pages occupied by compressor:                  10000.
      Pages stored in compressor:                   100000.
      "Translation faults":                     22039422097.
      """
    // (100000 + 200000 + 50000 + 25000 + 10000) * 16384 bytes
    let expected = 385_000.0 * 16384 / 1_048_576
    XCTAssertEqual(try Bench.parseResidentMiB(sampled), expected, accuracy: 1e-6)
  }

  func testGuestResidentRejectsGarbage() {
    XCTAssertThrowsError(try Bench.parseResidentMiB("nothing to parse"))
  }
}

final class CSVTests: XCTestCase {
  func testEscaping() {
    XCTAssertEqual(CSV.escape("plain"), "plain")
    XCTAssertEqual(CSV.escape("a,b"), "\"a,b\"")
    XCTAssertEqual(CSV.escape("say \"hi\""), "\"say \"\"hi\"\"\"")
    XCTAssertEqual(CSV.escape("two\nlines"), "\"two\nlines\"")
  }

  func testRowsCarryMachinePin() {
    let machine = Machine(
      model: "MacBookPro18,1", chip: "Apple M1 Pro", cores: 10, memoryBytes: 34_359_738_368,
      macOSVersion: "26.6.2", macOSBuild: "25G83", hostname: "test",
      tartVersion: "2.42.0", swiftVersion: "6.4.2", harnessRevision: "abc", harnessDirty: true)
    let row = BenchRow(
      runID: "run", metric: "E1.cold", driver: "tart", workload: "x", unit: "s",
      summary: Summary([1, 2]), note: "n, with comma")
    let csv = CSV.rows([row], machine: machine, guestImage: "guest", startedAt: "now")
    let lines = csv.split(separator: "\n")
    XCTAssertEqual(lines.count, 2)
    XCTAssertTrue(lines[1].contains("\"MacBookPro18,1\""))
    XCTAssertTrue(lines[1].contains("Apple M1 Pro"))
    XCTAssertTrue(lines[1].contains("guest"))
    XCTAssertTrue(lines[1].contains("abc"))
  }
}

final class FormatTests: XCTestCase {
  func testNumbers() {
    XCTAssertEqual(Format.number(0), "0")
    XCTAssertEqual(Format.number(1234.5), "1234")
    XCTAssertEqual(Format.number(12.345), "12.35")
    XCTAssertEqual(Format.number(1.2345), "1.234")
    XCTAssertEqual(Format.number(0.01234), "0.0123")
  }

  func testBytes() {
    XCTAssertEqual(Format.bytes(1024), "1.0 KiB")
    XCTAssertEqual(Format.bytes(1_048_576), "1.0 MiB")
  }
}
