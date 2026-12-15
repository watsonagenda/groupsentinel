import Foundation

public enum EngineClientError: Error, LocalizedError {
    case unauthorized
    case forbidden(String)          // 403：多数是漏 CSRF 头；必须原样暴露，不许静默吞
    case httpStatus(Int, String)    // 其它非 2xx，error 文本来自服务端
    case badResponse
    case transport(Error)

    /// 服务端要求二次确认（400 + code）。消息是中文原文，UI 原样展示。
    case needsConfirmation(ServerErrorCode, String)

    public var errorDescription: String? {
        switch self {
        case .unauthorized: return "未登录或会话已过期（令牌可能已变化）"
        case .forbidden(let msg): return "请求被拒绝：\(msg)"
        case .needsConfirmation(_, let msg): return msg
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

    public func getCards(lane: Lane? = nil, sessionID: String? = nil,
                         hours: Int? = nil, limit: Int? = nil) async throws -> CardsResponse {
        let url = cardsURL(lane: lane, sessionID: sessionID, hours: hours, limit: limit)
        return try await get(url: url)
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

    // MARK: - 写操作（第 3 步）

    /// 单条人工裁决。服务端错误原文（含需要二次确认的 code）原样抛给上层。
    @discardableResult
    public func postReview(seq: Int64, lane: Lane, category: String = "", note: String = "") async throws -> Int64 {
        let body: [String: Any] = [
            "seq": seq,
            "lane": lane.rawValue,
            "category": category,
            "note": note,
        ]
        let data = try await postJSON("/api/v1/reviews", dict: body)
        let ack = try decodeAck(data, as: ReviewAck.self)
        return ack.seq
    }

    /// 批量裁决。服务端自带上限（500 条）。
    public func postReviews(seqs: [Int64], lane: Lane) async throws -> BulkAck {
        let data = try await postJSON("/api/v1/reviews/batch",
                                      dict: ["seqs": seqs, "lane": lane.rawValue])
        return try decodeAck(data, as: BulkAck.self)
    }

    /// 一键同意：由服务端决定可同意的范围（它自己跳过拿不准的），壳不实现这条规则。
    public func postConfirmAuto(seqs: [Int64]) async throws -> BulkAck {
        let data = try await postJSON("/api/v1/reviews/confirm-auto", dict: ["seqs": seqs])
        return try decodeAck(data, as: BulkAck.self)
    }

    /// 保存画像。空串等价于清空（服务端语义：trim 后为空走 clearProfile）。
    @discardableResult
    public func putProfile(_ text: String) async throws -> String {
        let data = try await putJSON("/api/v1/profile", dict: ["profile": text])
        let resp = try decodeAck(data, as: ProfileResp.self)
        return resp.profile
    }

    /// 清空生成画像：删除 profile.md 并回退到 config.yaml 的基础兴趣描述。
    @discardableResult
    public func deleteProfile() async throws -> String {
        let data = try await sendWithBody(path: "/api/v1/profile",
                                          method: "DELETE", dict: nil)
        let resp = try decodeAck(data, as: ProfileResp.self)
        return resp.profile
    }

    /// 保存配置。二次确认由服务端裁决：换目标群 / 关闭演练必须分别带对应确认位，
    /// 服务端会返回 `code` 让 UI 弹确认，UI 不自行判断该不该放行。
    public func postConfig(_ req: ConfigPutRequest) async throws -> ConfigSaveAck {
        let body = try JSONEncoder().encode(req)
        let url = try urlFor(path: "/api/v1/config")
        let data = try await rawSend(url: url, method: "POST", body: body)
        return try decodeAck(data, as: ConfigSaveAck.self)
    }

    // MARK: - 训练 / 分析 / 规则 / 助理（第 4 步）

    public func getTrain() async throws -> TrainStatus {
        try await get("/api/v1/train")
    }

    public func startTrain(_ req: TrainStartRequest) async throws -> TrainStatus {
        let body = try JSONEncoder().encode(req)
        let data = try await rawSend(url: urlFor(path: "/api/v1/train/start"),
                                     method: "POST", body: body)
        return try decodeAck(data, as: TrainStatus.self)
    }

    public func stopTrain() async throws -> TrainStatus {
        let data = try await rawSend(url: urlFor(path: "/api/v1/train/stop"),
                                     method: "POST", body: nil)
        return try decodeAck(data, as: TrainStatus.self)
    }

    public func abandonTrain() async throws -> TrainStatus {
        let data = try await rawSend(url: urlFor(path: "/api/v1/train/abandon"),
                                     method: "POST", body: nil)
        return try decodeAck(data, as: TrainStatus.self)
    }

    public func getAnalysisStatus() async throws -> AnalysisStatus {
        try await get("/api/v1/analysis")
    }

    public func startAnalysis(_ req: AnalysisStartRequest = AnalysisStartRequest()) async throws -> AnalysisStartAck {
        let body = try JSONEncoder().encode(req)
        let data = try await rawSend(url: urlFor(path: "/api/v1/analysis"),
                                     method: "POST", body: body)
        return try decodeAck(data, as: AnalysisStartAck.self)
    }

    public func getAnalysis(id: String) async throws -> AnalysisRecord {
        try await get("/api/v1/analysis/\(urlEncoded(id))")
    }

    public func acceptAnalysis(id: String, _ req: AnalysisAcceptRequest) async throws -> AnalysisAcceptAck {
        let body = try JSONEncoder().encode(req)
        let data = try await rawSend(url: urlFor(path: "/api/v1/analysis/\(urlEncoded(id))/accept"),
                                     method: "POST", body: body)
        return try decodeAck(data, as: AnalysisAcceptAck.self)
    }

    public func getRules() async throws -> RulesResponse {
        try await get("/api/v1/rules")
    }

    public func createRule(_ req: RuleCreateRequest) async throws -> RuleMutationAck {
        let body = try JSONEncoder().encode(req)
        let data = try await rawSend(url: urlFor(path: "/api/v1/rules"),
                                     method: "POST", body: body)
        return try decodeAck(data, as: RuleMutationAck.self)
    }

    public func updateRule(id: String, _ req: RuleUpdateRequest) async throws -> RuleMutationAck {
        let body = try JSONEncoder().encode(req)
        let data = try await rawSend(url: urlFor(path: "/api/v1/rules/\(urlEncoded(id))"),
                                     method: "PUT", body: body)
        return try decodeAck(data, as: RuleMutationAck.self)
    }

    public func deleteRule(id: String) async throws -> RuleDeleteAck {
        let data = try await rawSend(url: urlFor(path: "/api/v1/rules/\(urlEncoded(id))"),
                                     method: "DELETE", body: nil)
        return try decodeAck(data, as: RuleDeleteAck.self)
    }

    public func replayRules(_ req: RuleReplayRequest) async throws -> RuleReplayResponse {
        let body = try JSONEncoder().encode(req)
        let data = try await rawSend(url: urlFor(path: "/api/v1/rules/replay"),
                                     method: "POST", body: body)
        return try decodeAck(data, as: RuleReplayResponse.self)
    }

    /// 助理调用模型可能需要近 2 分钟；这里单独使用服务端约定的长超时。
    public func assistantDraft(_ req: AssistantDraftRequest) async throws -> AssistantDraftResponse {
        let body = try JSONEncoder().encode(req)
        let data = try await rawSend(url: urlFor(path: "/api/v1/assistant/draft"),
                                     method: "POST", body: body,
                                     timeout: Self.assistantDraftTimeout)
        return try decodeAck(data, as: AssistantDraftResponse.self)
    }

    private func urlEncoded(_ value: String) -> String {
        var components = URLComponents()
        components.path = "/" + value
        // RFC 3986 path 保留 /，只转义路径段里的其它保留字符。
        return components.percentEncodedPath.dropFirst()
            .replacingOccurrences(of: "%2F", with: "/", options: .caseInsensitive)
    }

    // MARK: - 底层实现

    private func postJSON(_ path: String, dict: [String: Any]) async throws -> Data {
        try await sendWithBody(path: path, method: "POST", dict: dict)
    }

    private func putJSON(_ path: String, dict: [String: Any]) async throws -> Data {
        try await sendWithBody(path: path, method: "PUT", dict: dict)
    }

    /// 统一序列化 JSON 体并发请求；nil dict 表示无体（DELETE）。
    private func sendWithBody(path: String, method: String, dict: [String: Any]?) async throws -> Data {
        var body: Data? = nil
        if let dict {
            body = try JSONSerialization.data(withJSONObject: dict)
        }
        let url = try urlFor(path: path)
        return try await rawSend(url: url, method: method, body: body)
    }

    private func urlFor(path: String) throws -> URL {
        Self.endpointURL(panelURL: baseURL, path: path)
    }

    private func decodeAck<T: Decodable>(_ data: Data, as: T.Type) throws -> T {
        do { return try JSONDecoder().decode(T.self, from: data) }
        catch { throw EngineClientError.badResponse }
    }

    /// 拼一个面板端点 URL。
    ///
    /// 握手里的 `panel_url` 总是带尾斜杠（引擎 `PanelURL()` 拼死一个 `/`）。
    /// 直接 `appendingPathComponent` 会得到 `//api/v1/...`，Go 的
    /// `http.ServeMux` 把它当待清理路径回 301，URLSession 跟随重定向后
    /// 表现为 401。所以先把 base 的尾斜杠去掉再拼，保证路径只有一个斜杠。
    public static func endpointURL(panelURL: URL, path: String,
                                   query: [URLQueryItem] = []) -> URL {
        // 1) 规范化 base：去掉尾斜杠。URL.path 只读，经 URLComponents 改写。
        //    `path = ""` 是关键：留 "/" 会让 `appendingPathComponent` 拼出
        //    `//api/v1/...`，Go 的 ServeMux 回 301，表现为 401。
        //    只删尾斜杠本身，子路径前缀（反向代理场景）原样保留。
        var baseComps = URLComponents(url: panelURL, resolvingAgainstBaseURL: false)
        var p = baseComps?.path ?? ""
        while p.hasSuffix("/") { p.removeLast() }
        baseComps?.path = p
        let base = baseComps?.url ?? panelURL

        // 2) 在已规范化的 base 上拼端点路径，再挂查询参数。
        var comps = URLComponents(url: base.appendingPathComponent(path),
                                  resolvingAgainstBaseURL: false)
        if !query.isEmpty { comps?.queryItems = query }

        return comps?.url ?? base.appendingPathComponent(path)
    }

    // MARK: - 端点路径（单一真相）

    /// 看板卡片：引擎注册的是 `/api/v1/messages`。
    /// 这里曾经写成 `/api/v1/cards`，导致看板永远 404，而 `BoardView` 的空状态
    /// 会把 404 伪装成「这个范围里没有卡片」——所以路径必须有测试钉住。
    public static let cardsPath = "/api/v1/messages"

    /// 本客户端会请求的读路径（GET）。测试用它逐一比对引擎路由表。
    public var allReadPaths: [(method: String, path: String)] {
        [
            ("GET", "/api/v1/status"),
            ("GET", Self.cardsPath),
            ("GET", "/api/v1/groups"),
            ("GET", "/api/v1/digest/preview"),
            ("GET", "/api/v1/config"),
            ("GET", "/api/v1/reviews/stats"),
            ("GET", "/api/v1/profile"),
        ]
    }

    /// 本客户端会请求的写路径（GET 之外的动词）。测试同样逐一比对。
    public var allWritePaths: [(method: String, path: String)] {
        [
            ("POST", "/api/v1/reviews"),
            ("POST", "/api/v1/reviews/batch"),
            ("POST", "/api/v1/reviews/confirm-auto"),
            ("PUT", "/api/v1/profile"),
            ("DELETE", "/api/v1/profile"),
            ("POST", "/api/v1/config"),
            ("GET", "/api/v1/train"),
            ("POST", "/api/v1/train/start"),
            ("POST", "/api/v1/train/stop"),
            ("POST", "/api/v1/train/abandon"),
            ("GET", "/api/v1/analysis"),
            ("POST", "/api/v1/analysis"),
            ("POST", "/api/v1/analysis/{id}/accept"),
            ("GET", "/api/v1/rules"),
            ("POST", "/api/v1/rules"),
            ("PUT", "/api/v1/rules/{id}"),
            ("DELETE", "/api/v1/rules/{id}"),
            ("POST", "/api/v1/rules/replay"),
            ("POST", "/api/v1/assistant/draft"),
        ]
    }

    /// 取卡 URL（供测试与内部共用）。
    public func cardsURL(lane: Lane? = nil, sessionID: String? = nil,
                         hours: Int? = nil, limit: Int? = nil) -> URL {
        var q: [URLQueryItem] = []
        if let lane { q.append(.init(name: "lane", value: lane.rawValue)) }
        if let sessionID { q.append(.init(name: "session_id", value: sessionID)) }
        if let hours { q.append(.init(name: "hours", value: String(hours))) }
        if let limit { q.append(.init(name: "limit", value: String(limit))) }
        return Self.endpointURL(panelURL: baseURL, path: Self.cardsPath, query: q)
    }

    private func get<T: Decodable>(_ path: String, query: [URLQueryItem] = [],
                                   timeout: TimeInterval = EngineClient.defaultTimeout) async throws -> T {
        let url = Self.endpointURL(panelURL: baseURL, path: path, query: query)
        return try await get(url: url)
    }

    /// 直接吃一个已拼好的 URL（看板取卡等需要带多组查询参数时用）。
    /// 与按 path 的版本共用同一条发送链路：401 重读令牌重试一次、超时、错误映射。
    private func get<T: Decodable>(url: URL,
                                   timeout: TimeInterval = EngineClient.defaultTimeout) async throws -> T {
        do {
            let data = try await rawSend(url: url, method: "GET", body: nil)
            return try JSONDecoder().decode(T.self, from: data)
        } catch let e as EngineClientError {
            throw e
        } catch {
            throw EngineClientError.badResponse
        }
    }

    /// 真正发请求：401 重读令牌重试一次；错误文本来自服务端中文原文；返回原始 Data。
    private func rawSend(url: URL, method: String, body: Data?, timeout: TimeInterval = EngineClient.defaultTimeout) async throws -> Data {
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
            // 二次确认（400 + code）要能被 UI 识别，不能退化成一个普通错误。
            if http.statusCode == 400, let code = Self.confirmationCode(from: data) {
                throw EngineClientError.needsConfirmation(code, Self.errorMessage(from: data, fallback: "需要确认"))
            }
            throw EngineClientError.httpStatus(http.statusCode,
                                                 Self.errorMessage(from: data, fallback: "请求失败"))
        }
        return data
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

    /// 从错误体里挑 code；没有 code 就返回 nil（普通 400）。
    static func confirmationCode(from data: Data) -> ServerErrorCode? {
        guard let obj = try? JSONDecoder().decode(ServerConfigError.self, from: data),
              let code = obj.code else { return nil }
        return code
    }
}
