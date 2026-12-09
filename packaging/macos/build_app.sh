#!/bin/sh
# 生成 macOS 桌面壳「群哨.app」：
#   双击打开 = 启动 qunshao app（整条链路，断链自动修复）；
#   ⌘Q / 右键「退出」 = 监督器收尾，全部伴随进程干净退出（零残留）。
#
# 用法：packaging/macos/build_app.sh [目标目录]
#   缺省装到 ~/Applications；群哨部署目录可用 QUNSHAO_DIR 覆盖
#   （缺省 ~/groupsentinel-test/qunshao，与运维手册一致）。
set -eu

TARGET_DIR="${1:-$HOME/Applications}"
QS_DIR="${QUNSHAO_DIR:-$HOME/groupsentinel-test/qunshao}"
APP="$TARGET_DIR/群哨.app"

if [ ! -x "$QS_DIR/qunshao" ]; then
	echo "找不到 $QS_DIR/qunshao：先用 QUNSHAO_DIR 指定群哨部署目录" >&2
	exit 1
fi

SRC="$(mktemp -t qunshao-app).applescript"
trap 'rm -f "$SRC"' EXIT

# 把部署目录写进 AppleScript（转义反斜杠与双引号）。
QS_ESC=$(printf '%s' "$QS_DIR" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g')

cat > "$SRC" <<'APPLESCRIPT'
on run
	set qsDir to "__QS_DIR__"
	do shell script "cd " & quoted form of qsDir & " && nohup ./qunshao app -c config.yaml >> app-console.log 2>&1 & echo started"
end run

on quit
	try
		set qsDir to "__QS_DIR__"
		-- 通知监督器收尾：它会停掉全部伴随进程（TERM 进程组 → KILL），
		-- 删除状态文件后自己退出。这里最多等约 5 秒让它完成。
		do shell script "cd " & quoted form of qsDir & " && P=$(cat data/app.pid 2>/dev/null || true); if [ -n \"$P\" ] && ps -p \"$P\" -o command= | grep -q 'qunshao app'; then kill -TERM \"$P\"; i=0; while ps -p \"$P\" >/dev/null 2>&1 && [ $i -lt 12 ]; do sleep 0.4; i=$((i+1)); done; else pkill -TERM -f 'qunshao app -c config.yaml' >/dev/null 2>&1 || true; fi; echo ok"
	end try
	continue quit
end quit
APPLESCRIPT

sed -i '' "s|__QS_DIR__|$QS_ESC|g" "$SRC"

mkdir -p "$TARGET_DIR"
rm -rf "$APP"
osacompile -o "$APP" "$SRC"
/usr/libexec/PlistBuddy -c "Add :LSMultipleInstancesProhibited bool true" "$APP/Contents/Info.plist" 2>/dev/null ||
	/usr/libexec/PlistBuddy -c "Set :LSMultipleInstancesProhibited true" "$APP/Contents/Info.plist"

echo "已生成：$APP"
echo "双击打开整条链路；⌘Q 或右键「退出」= 全部关闭。"
