// swift-tools-version:6.0
import PackageDescription

// 群哨 macOS 原生界面（SwiftUI 壳）。
// 零第三方 Swift 包：只用系统框架（SwiftUI / AppKit / Foundation）。
let package = Package(
    name: "Qunshao",
    platforms: [.macOS(.v15)],
    products: [
        .library(name: "QunshaoEngine", targets: ["QunshaoEngine"]),
        .library(name: "QunshaoDesign", targets: ["QunshaoDesign"]),
        .executable(name: "Qunshao", targets: ["QunshaoApp"]),
    ],
    targets: [
        // Engine 层：进程管理 + HTTP 客户端 + 模型。禁止 import SwiftUI。
        .target(
            name: "QunshaoEngine",
            path: "Engine"
        ),
        // Design 层：令牌与通用组件。禁止 import QunshaoEngine。
        .target(
            name: "QunshaoDesign",
            path: "Design"
        ),
        // App 层：SwiftUI 界面，只做投影。
        .executableTarget(
            name: "QunshaoApp",
            dependencies: ["QunshaoEngine", "QunshaoDesign"],
            path: "App"
        ),
        .testTarget(
            name: "QunshaoEngineTests",
            dependencies: ["QunshaoEngine", "QunshaoApp"],
            path: "Tests/QunshaoEngineTests",
            exclude: ["Fixtures"]
        ),
        .testTarget(
            name: "QunshaoDesignTests",
            dependencies: ["QunshaoDesign"],
            path: "Tests/QunshaoDesignTests"
        ),
    ]
)
