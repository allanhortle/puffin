// swift-tools-version: 6.2
import PackageDescription

let package = Package(
    name: "Puffin",
    platforms: [.macOS(.v14)],
    dependencies: [
        // libghostty, prebuilt, with an AppKit view around it. Pinned: the
        // binary it downloads is whatever that release says it is.
        .package(url: "https://github.com/Lakr233/libghostty-spm.git", exact: "2.2.2026120701"),
    ],
    targets: [
        .executableTarget(
            name: "Puffin",
            dependencies: [.product(name: "GhosttyTerminal", package: "libghostty-spm")],
            path: "Sources/Puffin"
        ),
    ],
    swiftLanguageModes: [.v5]
)
