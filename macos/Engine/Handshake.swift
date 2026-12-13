import Foundation

/// 引擎在 `--managed` 模式下打到 stdout 的单行 JSON。
/// 字段由 `internal/app` 的 `panelHandshake` 定义；`api` 是协议版本。
public struct Handshake: Decodable, Sendable, Equatable {
    public let pid: Int
    public let panelURL: String
    public let tokenPath: String
    public let configPath: String
    public let version: String
    public let api: Int

    enum CodingKeys: String, CodingKey {
        case pid
        case panelURL = "panel_url"
        case tokenPath = "token_path"
        case configPath = "config_path"
        case version
        case api
    }

    /// 当前壳支持的握手协议版本。握手版本不匹配时宁可报错，也不要拿错字段去连。
    public static let supportedAPI = 1

    public var isSupported: Bool { api == Self.supportedAPI }

    /// 把单行文本解析成握手；非 JSON 行返回 nil（stdout 里可能混有日志）。
    /// 刻意用静态工厂而不是自定义 init，保留合成的 Decodable 实现。
    public static func parse(line: String) -> Handshake? {
        let trimmed = line.trimmingCharacters(in: .whitespacesAndNewlines)
        guard trimmed.hasPrefix("{"), let data = trimmed.data(using: .utf8) else { return nil }
        return try? JSONDecoder().decode(Handshake.self, from: data)
    }

    /// 面板基址，例如 http://127.0.0.1:8092/。
    public var panelBaseURL: URL? { URL(string: panelURL) }
}
