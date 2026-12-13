// swift-tools-version:5.9
// Lets the app's platform-independent core be unit tested with `swift test`
// on a Mac, without a simulator. The app target compiles the same files.
import PackageDescription

let package = Package(
    name: "FlipboardCore",
    platforms: [.macOS(.v13), .tvOS(.v17)],
    products: [.library(name: "FlipboardCore", targets: ["FlipboardCore"])],
    targets: [
        .target(name: "FlipboardCore", path: "FlipboardTV/Core", exclude: ["README.md"]),
        .testTarget(name: "FlipboardCoreTests", dependencies: ["FlipboardCore"], path: "Tests/FlipboardCoreTests"),
    ]
)
