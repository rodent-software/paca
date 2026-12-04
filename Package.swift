// swift-tools-version: 6.0
import PackageDescription

let package = Package(
  name: "paca",
  platforms: [.macOS(.v14)],
  targets: [
    .executableTarget(
      name: "paca",
      dependencies: ["PacaBench"],
      path: "Sources/paca"
    ),
    .target(
      name: "PacaBench",
      path: "Sources/PacaBench",
      swiftSettings: [.swiftLanguageMode(.v5)]
    ),
  ]
)
