// swift-tools-version: 6.0
import PackageDescription

let package = Package(
  name: "paca",
  platforms: [.macOS(.v14)],
  targets: [
    .executableTarget(
      name: "paca",
      dependencies: ["PacaBench", "PacaOCI"],
      path: "Sources/paca"
    ),
    .target(
      name: "PacaBench",
      path: "Sources/PacaBench",
      swiftSettings: [.swiftLanguageMode(.v5)]
    ),
    .target(
      name: "PacaOCI",
      path: "Sources/PacaOCI",
      swiftSettings: [.swiftLanguageMode(.v5)]
    ),
    .testTarget(
      name: "PacaBenchTests",
      dependencies: ["PacaBench"],
      path: "Tests/PacaBenchTests",
      swiftSettings: [.swiftLanguageMode(.v5)]
    ),
    .testTarget(
      name: "PacaOCITests",
      dependencies: ["PacaOCI"],
      path: "Tests/PacaOCITests",
      swiftSettings: [.swiftLanguageMode(.v5)]
    ),
  ]
)
