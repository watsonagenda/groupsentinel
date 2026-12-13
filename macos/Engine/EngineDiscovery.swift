import Foundation

/// 找到随 .app 一起打包的引擎二进制。
/// 打包布局：`Qunshao.app/Contents/MacOS/Qunshao`（本壳）
///          `Qunshao.app/Contents/Resources/qunshao-engine`（Go 引擎）
/// 开发时（swift run）回退到环境变量或仓库布局。
public enum EngineDiscovery {
    public static let bundleBinaryName = "qunshao-engine"

    public static func locate(bundle: Bundle = .main,
                              environment: [String: String] = ProcessInfo.processInfo.environment,
                              fileManager: FileManager = .default) -> URL? {
        // 1) 显式覆盖（CI / 调试）
        if let override = environment["QUNSHAO_ENGINE_PATH"], !override.isEmpty {
            let url = URL(fileURLWithPath: (override as NSString).expandingTildeInPath)
            if fileManager.isExecutableFile(atPath: url.path) { return url }
        }
        // 2) .app 包内 Resources
        if let resources = bundle.resourceURL {
            let url = resources.appendingPathComponent(bundleBinaryName)
            if fileManager.isExecutableFile(atPath: url.path) { return url }
        }
        // 3) 与壳二进制同目录（某些打包方式会把引擎放在 MacOS/）
        if let exe = Bundle.main.executableURL {
            let sibling = exe.deletingLastPathComponent().appendingPathComponent(bundleBinaryName)
            if fileManager.isExecutableFile(atPath: sibling.path) { return sibling }
        }
        return nil
    }
}
