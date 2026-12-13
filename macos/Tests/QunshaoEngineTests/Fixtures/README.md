# 契约夹具

这里的 `*.json` 由 Go 侧生成并提交：

```sh
UPDATE_CONTRACT=1 go test ./internal/webui -run TestContractFixtures -count=1
```

CI 的 `swift-app` job 会在 `swift test` 前把这些文件复制进来，
保证 Go 与 Swift 解码的是同一批真实响应（合同门）。
