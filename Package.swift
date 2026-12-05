// swift-tools-version: 6.0
import PackageDescription

let package = Package(
  name: "paca",
  platforms: [.macOS(.v14)],
  targets: [
    .executableTarget(
      name: "paca",
      dependencies: ["PacaBench", "PacaOCI", "PacaRuntime", "PacaSupport"],
      path: "Sources/paca",
      swiftSettings: [.swiftLanguageMode(.v5)]
    ),
    .target(
      name: "PacaProtocol",
      path: "Sources/PacaProtocol",
      swiftSettings: [.swiftLanguageMode(.v5)]
    ),
    .executableTarget(
      name: "paca-agent",
      dependencies: ["PacaProtocol"],
      path: "Sources/paca-agent",
      swiftSettings: [.swiftLanguageMode(.v5)]
    ),
    .target(
      name: "PacaSupport",
      path: "Sources/PacaSupport",
      swiftSettings: [.swiftLanguageMode(.v5)]
    ),
    .target(
      name: "PacaBench",
      dependencies: ["PacaSupport"],
      path: "Sources/PacaBench",
      swiftSettings: [.swiftLanguageMode(.v5)]
    ),
    .target(
      name: "PacaRuntime",
      dependencies: ["PacaSupport", "PacaOCI", "PacaProtocol"],
      path: "Sources/PacaRuntime",
      swiftSettings: [.swiftLanguageMode(.v5)]
    ),
    .target(
      name: "PacaOCI",
      path: "Sources/PacaOCI",
      swiftSettings: [.swiftLanguageMode(.v5)]
    ),
    .testTarget(
      name: "PacaBenchTests",
      dependencies: ["PacaBench", "PacaSupport"],
      path: "Tests/PacaBenchTests",
      swiftSettings: [.swiftLanguageMode(.v5)]
    ),
    .testTarget(
      name: "PacaOCITests",
      dependencies: ["PacaOCI"],
      path: "Tests/PacaOCITests",
      swiftSettings: [.swiftLanguageMode(.v5)]
    ),
    .testTarget(
      name: "PacaProtocolTests",
      dependencies: ["PacaProtocol"],
      path: "Tests/PacaProtocolTests",
      swiftSettings: [.swiftLanguageMode(.v5)]
    ),
    .testTarget(
      name: "PacaRuntimeTests",
      dependencies: ["PacaRuntime", "PacaSupport"],
      path: "Tests/PacaRuntimeTests",
      swiftSettings: [.swiftLanguageMode(.v5)]
    ),
  ]
)
