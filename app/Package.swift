// swift-tools-version:5.9
import PackageDescription

// DanKit (protocol, socket server, inbox logic) is plain Foundation and builds
// and tests on Linux too. The app itself needs AppKit, so it is only part of
// the package when building on macOS.
var products: [Product] = [
    .library(name: "DanKit", targets: ["DanKit"]),
]
var targets: [Target] = [
    .target(name: "DanKit"),
    .testTarget(name: "DanKitTests", dependencies: ["DanKit"]),
]

#if os(macOS)
products.append(.executable(name: "Dan", targets: ["DanApp"]))
targets.append(.executableTarget(name: "DanApp", dependencies: ["DanKit"]))
#endif

let package = Package(
    name: "Dan",
    platforms: [.macOS(.v13)],
    products: products,
    targets: targets
)
