import Foundation

public enum EngineClientError: Error, LocalizedError {
    case unauthorized
    case forbidden(String)          // 403：多数是漏 CSRF 头；必须原样暴露，不许静默吞
    case httpStatus(Int, String)    // 其它非 2xx，error 文本来自服务端
    case badResponse
    case transport(Error)

    public var errorDescription: String? {
        switch self {
        case .unauthorized: return "未登录或会话已过期（令牌可能已变化）"
        case .forbidden(let msg): return "请求被拒绝：\(msg)"
        case .httpStatus(let code, let msg): return code == 0 ? msg : "HTTP \(code)：\(msg)"
        case .badResponse: return "服务端返回了无法解析的响应"
        case .transport(let e): return "无法连接群哨引擎：\(e.localizedDescription)"
        }
    }
}

/// 引擎 HTTP 的单点收口：
/// - 统一注入 `Authorization: Bearer`、`X-Qunshao-WebUI: 1`、`Content-Type: application/json`
/// - 401 时重读令牌并重试一次（令牌可能被「重置令牌」换掉）
/// - 按端点给独立超时（assistant/draft 最长 2 分钟）
///
/// 禁止在 SwiftUI View 里直接 fetch；所有网络只经过这里。
public final class EngineClient: @unchecked Sendable {
    public static let defaultTimeout: TimeInterval = 60
    public static let assistantDraftTimeout: TimeInterval = 130 // 服务端最长 2 分钟，留余量

    fileprivate(set) var baseURL: URL
    fileprivate let tokenPath: String
    private let session: URLSession
    private var cachedToken: String?
    private let lock = NSLock()

    public init(panelURL: URL, tokenPath: String, session: URLSession = .shared) {
        self.baseURL = panelURL
        self.tokenPath = tokenPath
        self.session = session
    }

    /// 由握手构造客户端。token_path 常是相对路径（storage.path 写成 data），
    /// 用握手里的 config_path 解析成绝对路径。
    public static func from(handshake: Handshake, session: URLSession = .shared) throws -> EngineClient {
        guard let url = handshake.panelBaseURL else { throw EngineClientError.badResponse }
        if handshake.tokenPath.hasPrefix("/") {
            return EngineClient(panelURL: url, tokenPath: handshake.tokenPath, session: session)
        }
        let dir = URL(fileURLWithPath: handshake.configPath).deletingLastPathComponent()
        let resolved = URL(fileURLWithPath: handshake.tokenPath, relativeTo: dir).standardizedFileURL
        return EngineClient(panelURL: url, tokenPath: resolved.path, session: session)
    }

    /// token_path 常是相对路径（storage.path 写成 data）；以握手里的 config_path
    /// 所在目录为基准解析，得到稳定的绝对路径。
    public func resolveTokenPath(configPath: String) -> URL {
        if tokenPath.hasPrefix("/") {
            return URL(fileURLWithPath: tokenPath)
        }
        let dir = URL(fileURLWithPath: configPath).deletingLastPathComponent()
        return URL(fileURLWithPath: tokenPath, relativeTo: dir).standardizedFileURL
    }

    // MARK: - 读取令牌

    /// 从 `webui_token` 读取令牌。令牌只在内存里用，绝不写日志/URL/进程参数。
    private func loadToken(forceReload: Bool = false) throws -> String {
        lock.lock()
        defer { lock.unlock() }
        if !forceReload, let cached = cachedToken, !cached.isEmpty { return cached }
        guard let data = try? Data(contentsOf: URL(fileURLWithPath: tokenPath)),
              let raw = String(data: data, encoding: .utf8) else {
            throw EngineClientError.unauthorized
        }
        let token = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !token.isEmpty else { throw EngineClientError.unauthorized }
        cachedToken = token
        return token
    }


    /// 由外部显式要求刷新（例如收到 401 后）。
    public func invalidateToken() {
        lock.lock(); cachedToken = nil; lock.unlock()
    }

    // MARK: - 请求入口

    public func getStatus() async throws -> StatusResponse {
        try await get("/api/v1/status")
    }

    public func getCards(lane: Lane? = nil, hours: Int? = nil, limit: Int? = nil) async throws -> CardsResponse {
        var q: [URLQueryItem] = []
        if let lane { q.append(.init(name: "lane", value: lane.rawValue)) }
        if let hours { q.append(.init(name: "hours", value: String(hours))) }
        if let limit { q.append(.init(name: "limit", value: String(limit))) }
        return try await get("/api/v1/cards", query: q)
    }

    public func getGroups() async throws -> GroupsResponse {
        try await get("/api/v1/groups")
    }

    public func getDigestPreview(hours: Int? = nil) async throws -> DigestPreview {
        var q: [URLQueryItem] = []
        if let hours { q.append(.init(name: "hours", value: String(hours))) }
        return try await get("/api/v1/digest/preview", query: q)
    }

    public func getConfig() async throws -> ConfigSnapshot {
        try await get("/api/v1/config")
    }

    /// 效果检查（只读）。scopeHours 与 Web 面板的 SCOPES 取值一致。
    public func getReviewStats(scopeHours: Int = 24, limit: Int = 1000) async throws -> ReviewStats {
        let q: [URLQueryItem] = [
            .init(name: "hours", value: String(scopeHours)),
            .init(name: "limit", value: String(limit)),
        ]
        return try await get("/api/v1/reviews/stats", query: q)
    }

    // MARK: - 底层实现

    private func get<T: Decodable>(_ path: String, query: [URLQueryItem] = [],
                                   timeout: TimeInterval = EngineClient.defaultTimeout) async throws -> T {
        var comps = URLComponents(url: baseURL.appendingPathComponent(path), resolvingAgainstBaseURL: false)
        if !query.isEmpty { comps?.queryItems = query }
        guard let url = comps?.url else { throw EngineClientError.badResponse }
        return try await send(url: url, method: "GET", body: nil, timeout: timeout)
    }

    private func send<T: Decodable>(url: URL, method: String, body: Data?,
                                    timeout: TimeInterval) async throws -> T {
        func makeRequest(token: String) -> URLRequest {
            var req = URLRequest(url: url, timeoutInterval: timeout)
            req.httpMethod = method
            req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
            req.setValue("1", forHTTPHeaderField: "X-Qunshao-WebUI")
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
            req.httpBody = body
            return req
        }

        var token = try loadToken()
        var (data, response, error) = try await perform(makeRequest(token: token))
        if let http = response as? HTTPURLResponse, http.statusCode == 401 {
            // 令牌可能刚被重置：重读一次再试，只重试一次。
            token = try loadToken(forceReload: true)
            (data, response, error) = try await perform(makeRequest(token: token))
        }
        if let error { throw EngineClientError.transport(error) }
        guard let http = response as? HTTPURLResponse else { throw EngineClientError.badResponse }
        if http.statusCode == 403 {
            throw EngineClientError.forbidden(Self.errorMessage(from: data, fallback: "权限不足"))
        }
        guard (200..<300).contains(http.statusCode) else {
            throw EngineClientError.httpStatus(http.statusCode,
                                                 Self.errorMessage(from: data, fallback: "请求失败"))
        }
        do {
            return try JSONDecoder().decode(T.self, from: data)
        } catch {
            throw EngineClientError.badResponse
        }
    }

    private func perform(_ req: URLRequest) async throws -> (Data, URLResponse?, Error?) {
        do {
            let (data, resp) = try await session.data(for: req)
            return (data, resp, nil)
        } catch {
            return (Data(), nil, error)
        }
    }

    private static func errorMessage(from data: Data, fallback: String) -> String {
        if let e = try? JSONDecoder().decode(ServerError.self, from: data), !e.error.isEmpty {
            return e.error
        }
        return fallback
    }
}
