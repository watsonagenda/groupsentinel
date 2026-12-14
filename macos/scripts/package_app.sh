#!/bin/sh
# 把 Swift 壳 + Go 引擎打成单个 .app，再压成一个 zip。
#
# 布局：
#   群哨（预览）.app/Contents/MacOS/Qunshao          ← Swift 可执行
#   群哨（预览）.app/Contents/Resources/qunshao-engine ← Go 引擎
#
# 预览包用独立 CFBundleIdentifier 与显示名，可与旧「群哨.app」并存。
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
REPO_ROOT="$(cd "$ROOT/.." && pwd)"
VERSION="${VERSION:-0.0.0}"
DIST="$ROOT/dist"
APP="$DIST/群哨（预览）.app"
ICON_PNG="${QUNSHAO_ICON_PNG:-$REPO_ROOT/packaging/macos/icon.png}"
MAKE_ICNS="${QUNSHAO_MAKE_ICNS:-$REPO_ROOT/packaging/macos/make_icns.sh}"

# 1) Swift 可执行（release 构建）
SWIFT_BIN="$ROOT/.build/release/Qunshao"
if [ ! -x "$SWIFT_BIN" ]; then
	SWIFT_BIN="$(find "$ROOT/.build" -type f -name Qunshao -perm -111 | head -n1 || true)"
fi
[ -x "$SWIFT_BIN" ] || {
	echo "找不到 Swift 可执行（先 swift build -c release）：$ROOT/.build/release/Qunshao" >&2
	exit 1
}

# 2) Go 引擎（CI 已交叉编译好；本机若无 Go 也可直接复用）
ENGINE_BIN="${QUNSHAO_ENGINE_BIN:-$ROOT/.build/qunshao-engine}"
[ -x "$ENGINE_BIN" ] || {
	echo "找不到 Go 引擎：$ENGINE_BIN（可用 QUNSHAO_ENGINE_BIN 指定）" >&2
	exit 1
}

rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
cp "$SWIFT_BIN" "$APP/Contents/MacOS/Qunshao"
cp "$ENGINE_BIN" "$APP/Contents/Resources/qunshao-engine"
chmod +x "$APP/Contents/MacOS/Qunshao" "$APP/Contents/Resources/qunshao-engine"
"$MAKE_ICNS" "$ICON_PNG" "$APP/Contents/Resources/AppIcon.icns"
[ -s "$APP/Contents/Resources/AppIcon.icns" ] || {
	echo "应用图标资源缺失：$APP/Contents/Resources/AppIcon.icns" >&2
	exit 1
}

cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleName</key><string>群哨（预览）</string>
	<key>CFBundleDisplayName</key><string>群哨（预览）</string>
	<key>CFBundleIdentifier</key><string>com.watsonagenda.qunshao.preview</string>
	<key>CFBundleExecutable</key><string>Qunshao</string>
	<key>CFBundlePackageType</key><string>APPL</string>
	<key>CFBundleIconFile</key><string>AppIcon</string>
	<key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
	<key>CFBundleShortVersionString</key><string>${VERSION}</string>
	<key>CFBundleVersion</key><string>${VERSION}</string>
	<key>LSMinimumSystemVersion</key><string>15.0</string>
	<key>NSHighResolutionCapable</key><true/>
	<key>NSAppTransportSecurity</key>
	<dict>
		<key>NSAllowsLocalNetworking</key><true/>
	</dict>
</dict>
</plist>
PLIST

# ad-hoc 签名：未购开发者证书也能本地运行。
codesign --force --deep --sign - "$APP" >/dev/null 2>&1 || true

ZIP="$DIST/qunshao-macos-preview-arm64.zip"
rm -f "$ZIP"
ditto -c -k --keepParent "$APP" "$ZIP"
echo "已生成：$ZIP"
