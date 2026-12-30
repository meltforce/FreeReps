// swift-tools-version:5.9
import PackageDescription

// The part of the app that is free of HealthKit and UIKit, built on its own so that
// `swift test` runs its tests without a simulator. The app itself is built from
// FreeReps.xcodeproj, which compiles the same files.
let package = Package(
    name: "FreeRepsLogic",
    platforms: [.macOS(.v14)],
    targets: [
        .target(name: "FreeRepsLogic", path: "Sources/FreeReps/Logic"),
        .testTarget(name: "LogicTests", dependencies: ["FreeRepsLogic"], path: "Tests/LogicTests"),
    ]
)
