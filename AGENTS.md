# AGENTS.md — 给 AI 协作者（Codex）的开发须知

> 这个仓库的实现由 Codex（新手程序员）完成，需求与最终审核由产品经理 / 审核人（Claude）负责。
> 开工前先读 `README.md`（用户文档）和拿到的《功能需求》。

## 六条红线（写死在代码与测试里，任何 PR 不得放松）

1. 只监控 `rules.group_allowlist` 里的群；面板任何时候不得展示与监控无关的群
2. 所有外发只允许 `sink.group_id` 唯一目标群，发往别处直接报错（有测试锁死）
3. 没有任何私聊能力：私聊事件一律丢弃；动作白名单仅 `send_group_msg` / `get_group_info` / `get_group_list`
4. 命令只有「目标群内、主号本人」一个入口，回复只回该群
5. 默认演练模式；模型拿不准的消息进「待定」，绝不外发
6. 目标群每小时 / 每日转发限流

## 构建与测试

- 本机可能没有 Go 工具链——**优先交给 GitHub Actions**：推分支、开 PR，然后
  `gh pr checks <PR号> --watch`
- 本机有 Go 时：`go build ./... && go vet ./... && go test ./... -race -count=1`
- CI：ubuntu `test`（build / vet / JS 语法 / test -race）；macOS `gui-build`（`CGO_ENABLED=1 go build -tags gui` + 打包「群哨.app」）

## 工作方式

- 小步提交；一个 PR 只做一件事；提交信息用中文，说明「做了什么、为什么」
- 提交信息与 PR 描述不要带任何 AI 工具署名（`Co-Authored-By: …`、「Generated with …」等）
- 「做好了」不算数：交付前跑测试 / CI，界面改动要用真浏览器验证；PR 里附证据
- 新配置必须同时进 `init` 模板、配置校验、默认值、README；行为变化必须有测试
- 外部调用（模型、搜索）一律 fail-open：失败不阻断原有转发流程
- 不要把内容发往任何新目的地；不要扩大协议端动作白名单
- 发版由维护者打 `v*` 标签（自动产出四平台二进制 + `qunshao-macos-arm64.zip`）；不要自行打标签

## 代码地图

- `cmd/qunshao/`：入口与 `init` 配置模板
- `internal/pipeline/`：攒批 → 判定 → 政策（活动升降级 / 核实）→ 转发
- `internal/llm/`：OpenAI 兼容客户端、判定契约（`Verdict`）
- `internal/verify/`：转发前核实的搜索 + 判定
- `internal/onebot/`：协议端 WS 与动作白名单（红线所在）
- `internal/sink/`：单目标群发送与限流（红线所在）
- `internal/webui/`：本地面板（127.0.0.1、令牌 + CSRF、无发送入口）
- `internal/desktop/`：macOS 原生窗口（`-tags gui && darwin`，webview_go）
- `packaging/macos/`：`build_gui_app.sh`（原生 .app）与 `build_app.sh`（命令行壳）

## 文档

- 用户向：`README.md`，面向完全不懂的用户
- 数据与隐私表述必须与 README「数据会去哪里」一致：消息正文会发给用户配置的模型（可能为云端）；核实开启后消息关键词会发给搜索服务商（默认关闭）
