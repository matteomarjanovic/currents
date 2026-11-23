// swift-tools-version: 6.1
// This is a Skip (https://skip.dev) package.
import PackageDescription

let package = Package(
    name: "mobile",
    defaultLocalization: "en",
    platforms: [.iOS("17.4"), .macOS("14.4")],
    products: [
        .library(name: "Currents", type: .dynamic, targets: ["Currents"]),
    ],
    dependencies: [
        .package(url: "https://github.com/skiptools/skip.git", from: "1.9.21"),
        .package(url: "https://github.com/skiptools/skip-ui.git", from: "1.0.0"),
        .package(url: "https://github.com/skiptools/skip-kit.git", from: "1.0.0"),
        .package(url: "https://github.com/skiptools/skip-keychain.git", "0.0.0"..<"2.0.0"),
        .package(url: "https://github.com/skiptools/skip-authentication-services.git", "0.0.0"..<"2.0.0")
    ],
    targets: [
        .target(name: "Currents", dependencies: [
            .product(name: "SkipUI", package: "skip-ui"),
            .product(name: "SkipKit", package: "skip-kit"),
            .product(name: "SkipKeychain", package: "skip-keychain"),
            .product(name: "SkipAuthenticationServices", package: "skip-authentication-services")
        ], resources: [.process("Resources")], plugins: [.plugin(name: "skipstone", package: "skip")]),
        .testTarget(name: "CurrentsTests", dependencies: ["Currents"]),
    ],
    swiftLanguageModes: [.v5]
)
