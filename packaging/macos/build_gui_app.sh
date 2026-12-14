#!/bin/sh
# 把 `-tags gui` 构建的 qunshao 打包成原生桌面应用「群哨.app」：
#   双击 = 打开窗口（整条链路在窗口后面跑，断链自动修复）；
#   关窗 / ⌘Q / 右键「退出」 = 监督器收尾，全部伴随进程干净退出（零残留）。
# 与旧版 AppleScript 壳不同：这是真窗口（WKWebView 承载本地面板）。
#
# 用法：packaging/macos/build_gui_app.sh <qunshao-gui 二进制> [输出目录]
#   VERSION 环境变量决定版本号（缺省 0.0.0）
set -eu

BIN="${1:?用法: build_gui_app.sh <qunshao-gui 二进制> [输出目录]}"
OUT_DIR="${2:-dist}"
VERSION="${VERSION:-0.0.0}"
APP="$OUT_DIR/群哨.app"
SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
ICON_PNG="${QUNSHAO_ICON_PNG:-$SCRIPT_DIR/icon.png}"
MAKE_ICNS="${QUNSHAO_MAKE_ICNS:-$SCRIPT_DIR/make_icns.sh}"

[ -x "$BIN" ] || {
	echo "找不到可执行文件：$BIN" >&2
	exit 1
}

rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
cp "$BIN" "$APP/Contents/MacOS/qunshao"
chmod +x "$APP/Contents/MacOS/qunshao"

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
	<key>CFBundleName</key><string>群哨</string>
	<key>CFBundleDisplayName</key><string>群哨</string>
	<key>CFBundleIdentifier</key><string>com.watsonagenda.qunshao</string>
	<key>CFBundleExecutable</key><string>qunshao</string>
	<key>CFBundlePackageType</key><string>APPL</string>
	<key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
	<key>CFBundleShortVersionString</key><string>$VERSION</string>
	<key>CFBundleVersion</key><string>$VERSION</string>
	<key>CFBundleIconFile</key><string>AppIcon</string>
	<key>LSMinimumSystemVersion</key><string>15.0</string>
	<key>NSHighResolutionCapable</key><true/>
	<key>LSMultipleInstancesProhibited</key><true/>
	<key>LSApplicationCategoryType</key><string>public.app-category.utilities</string>
	<key>NSAppTransportSecurity</key>
	<dict>
		<!-- 面板是本机 127.0.0.1 的 HTTP，放行本地网络即可 -->
		<key>NSAllowsLocalNetworking</key><true/>
	</dict>
</dict>
</plist>
PLIST

# ad-hoc 签名：未购开发者证书也能运行；对外分发的 Gatekeeper 提示见 README。
codesign --force --deep --sign - "$APP" >/dev/null 2>&1 || true

echo "已生成：${APP}（版本 ${VERSION}）"
echo "提示：把 deploy_dir.txt（内容为部署目录路径，例如 ~/groupsentinel-test/qunshao）"
echo "     放在 .app 旁边，双击启动就会自动找到既有配置；全新用户会在 ~/qunshao 生成模板。"
