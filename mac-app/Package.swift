// swift-tools-version: 6.0
// GoDeep for macOS: the menu bar icon and native window of hosted godeep.
// Started from sqlswift (its design tokens, smart cell formatting and grid
// chrome); talks pkg/hostipc to `godeep --tray` over the per-user control
// socket. Zero third-party dependencies, as in sqlswift.
import PackageDescription

let package = Package(
    name: "GoDeepMac",
    platforms: [.macOS(.v14), .iOS(.v17)],
    products: [
        .library(name: "GoDeepKit", targets: ["GoDeepKit"]),
        .executable(name: "GoDeep", targets: ["GoDeepApp"]),
        .executable(name: "godeep-checks", targets: ["GoDeepChecks"]),
    ],
    dependencies: [],
    targets: [
        // No UI: the hostipc client, the daemon launcher and the table engine.
        .target(name: "GoDeepKit", path: "Sources/GoDeepKit"),
        // The menu bar app (AppKit + SwiftUI).
        .executableTarget(name: "GoDeepApp", dependencies: ["GoDeepKit"], path: "Sources/GoDeepApp"),
        // Tests, as an executable: Command Line Tools ship neither XCTest nor
        // Swift Testing. Pure logic, then the real daemon over the real socket.
        .executableTarget(name: "GoDeepChecks", dependencies: ["GoDeepKit"], path: "Sources/GoDeepChecks"),
    ]
)
