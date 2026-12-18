#!/bin/sh
# 把 Swift 壳 + Go 引擎打成单个 .app，再压成一个 zip。
#
# 布局：
#   ${APP_NAME}.app/Contents/MacOS/Qunshao          ← Swift 可执行
#   ${APP_NAME}.app/Contents/Resources/qunshao-engine ← Go 引擎
#   ${APP_NAME}.app/Contents/Resources/qunshao-msgengine ← 消息引擎资源
#
# 预览包保持独立 CFBundleIdentifier；正式发布由调用方传 APP_NAME/BUNDLE_ID。
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
REPO_ROOT="$(cd "$ROOT/.." && pwd)"
VERSION="${VERSION:-0.7.0}"
APP_NAME="${APP_NAME:-群哨（预览）}"
BUNDLE_ID="${BUNDLE_ID:-com.watsonagenda.qunshao.preview}"
DIST="$ROOT/dist"
ZIP_PATH="${ZIP_PATH:-$DIST/qunshao-macos-preview-arm64.zip}"
APP="$DIST/$APP_NAME.app"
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

MSGENGINE_RESOURCE="${QUNSHAO_MSGENGINE_RESOURCE:-$REPO_ROOT/protocol-resource/qunshao-msgengine}"
if [ ! -f "$MSGENGINE_RESOURCE/napcat.mjs" ] || [ ! -f "$MSGENGINE_RESOURCE/package.json" ] ||
   [ ! -f "$MSGENGINE_RESOURCE/manifest.json" ]; then
	echo "找不到消息引擎资源目录：$MSGENGINE_RESOURCE" >&2
	exit 1
fi

rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
cp "$SWIFT_BIN" "$APP/Contents/MacOS/Qunshao"
cp "$ENGINE_BIN" "$APP/Contents/Resources/qunshao-engine"
cp -R "$MSGENGINE_RESOURCE" "$APP/Contents/Resources/qunshao-msgengine"
chmod +x "$APP/Contents/MacOS/Qunshao" "$APP/Contents/Resources/qunshao-engine"
if ! "$MAKE_ICNS" "$ICON_PNG" "$APP/Contents/Resources/AppIcon.icns"; then
	echo "应用图标生成失败：请检查 $ICON_PNG 是否存在且为 1024x1024" >&2
	exit 1
fi

cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleName</key><string>${APP_NAME}</string>
	<key>CFBundleDisplayName</key><string>${APP_NAME}</string>
	<key>CFBundleIdentifier</key><string>${BUNDLE_ID}</string>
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

	rm -f "$ZIP_PATH"
	ditto -c -k --keepParent "$APP" "$ZIP_PATH"
	echo "已生成：$ZIP_PATH"
