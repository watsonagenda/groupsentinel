#!/bin/sh
# 真引擎零残留冒烟：启动 → 解析握手 → Bearer 调 /api/v1/status → SIGTERM → 断言进程树清空。
# 只用离线配置（LLM off、无伴随进程），不碰真 QQ。
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
ENGINE="${QUNSHAO_ENGINE_BIN:-$ROOT/.build/qunshao-engine}"
[ -x "$ENGINE" ] || {
	echo "找不到引擎：$ENGINE" >&2
	exit 1
}

WORK="$(mktemp -d)"
LOG="$WORK/engine.log"
HANDSHAKE="$WORK/handshake.json"
PID=""

cleanup() {
	if [ -n "${PID:-}" ] && kill -0 "$PID" 2>/dev/null; then
		kill -TERM "$PID" 2>/dev/null || true
		sleep 1
		kill -KILL "$PID" 2>/dev/null || true
	fi
	rm -rf "$WORK"
}
trap cleanup EXIT

cat > "$WORK/config.yaml" <<'YAML'
account:
  master_qq: ""
  bot_qq: ""
source:
  host: 127.0.0.1
  port: 0
  access_token: "smoke-token"
rules:
  group_allowlist:
    - "123456"
  drop_patterns: []
  keep_patterns: []
  sender_blacklist: []
  sender_whitelist: []
llm:
  provider: off
  base_url: ""
  api_key: ""
  model: ""
  interest_profile: "冒烟测试"
  max_examples: 8
  timeout_seconds: 30
  batch:
    max_size: 15
    max_wait_seconds: 20
activity:
  enabled: true
  promote_simple: true
  dedup_minutes: 360
cluster:
  enabled: true
  window_seconds: 600
verify:
  enabled: false
  search: {provider: "", api_key: ""}
  max_per_hour: 10
  daily_cap: 50
  timeout_seconds: 12
  max_results: 5
sink:
  group_id: "654321"
  dry_run: true
  max_per_hour: 20
  daily_cap: 200
digest:
  time: "21:00"
  hours: 24
storage:
  path: data
webui:
  enabled: true
  host: 127.0.0.1
  port: 18092
  allow_remote: false
  session_days: 7
train:
  target_count: 400
  target_hours: 168
  max_count: 1000
  min_confirmed: 30
YAML

(
	cd "$WORK"
	exec "$ENGINE" app --managed -c config.yaml > "$HANDSHAKE" 2> "$LOG"
) &
PID=$!

i=0
while [ ! -s "$HANDSHAKE" ]; do
	i=$((i+1))
	if [ "$i" -gt 200 ]; then
		echo "超时：引擎没打出握手行" >&2
		cat "$LOG" >&2
		exit 1
	fi
	if ! kill -0 "$PID" 2>/dev/null; then
		echo "引擎提前退出" >&2
		cat "$LOG" >&2
		exit 1
	fi
	sleep 0.1
done

LINE="$(head -n1 "$HANDSHAKE")"
PANEL_URL=$(printf '%s' "$LINE" | sed -n 's/.*"panel_url":"\([^"]*\)".*/\1/p')
TOKEN_PATH=$(printf '%s' "$LINE" | sed -n 's/.*"token_path":"\([^"]*\)".*/\1/p')
CONFIG_PATH=$(printf '%s' "$LINE" | sed -n 's/.*"config_path":"\([^"]*\)".*/\1/p')
if [ -z "$PANEL_URL" ] || [ -z "$TOKEN_PATH" ] || [ -z "$CONFIG_PATH" ]; then
	echo "握手字段不完整：$LINE" >&2
	exit 1
fi
if printf '%s' "$LINE" | grep -q '"token":'; then
	echo "握手泄漏了令牌本体：$LINE" >&2
	exit 1
fi
# token_path 相对时以配置目录为基准（storage.path 常写成 data）
case "$TOKEN_PATH" in
	/*) ;;
	*) TOKEN_PATH="$(dirname "$CONFIG_PATH")/$TOKEN_PATH" ;;
esac
if [ ! -f "$TOKEN_PATH" ]; then
	echo "令牌文件不存在：$TOKEN_PATH" >&2
	exit 1
fi
echo "握手：$LINE"

STATUS="$WORK/status.json"
i=0
while [ ! -s "$STATUS" ]; do
	i=$((i+1))
	if [ "$i" -gt 100 ]; then
		echo "面板没就绪" >&2
		cat "$LOG" >&2
		exit 1
	fi
	curl -fsS -H "Authorization: Bearer $(tr -d '\n' < "$TOKEN_PATH")" \
		"${PANEL_URL}api/v1/status" -o "$STATUS" 2>/dev/null || true
	[ -s "$STATUS" ] || sleep 0.1
done
grep -q '"version"' "$STATUS" || {
	echo "status 响应缺少 version" >&2
	cat "$STATUS" >&2
	exit 1
}
echo "status OK：$(head -c 120 "$STATUS")"

kill -TERM "$PID"
i=0
while kill -0 "$PID" 2>/dev/null; do
	i=$((i+1))
	if [ "$i" -gt 100 ]; then
		echo "SIGTERM 后 10 秒仍未退出" >&2
		exit 1
	fi
	sleep 0.1
done
echo "引擎已退出"

if pgrep -fl "$(basename "$ENGINE")" >/dev/null 2>&1; then
	echo "仍有残留引擎进程：" >&2
	pgrep -fl "$(basename "$ENGINE")" >&2
	exit 1
fi
echo "零残留 OK"
