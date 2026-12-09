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

[ -x "$BIN" ] || {
	echo "找不到可执行文件：$BIN" >&2
	exit 1
}

rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
cp "$BIN" "$APP/Contents/MacOS/qunshao"
chmod +x "$APP/Contents/MacOS/qunshao"

# 图标：icon.png 在 packaging/macos/ 里，转成 AppIcon.icns（可选）。
if [ -f packaging/macos/icon.png ]; then
	ICONSET="$(mktemp -d)/AppIcon.iconset"
	mkdir -p "$ICONSET"
	for spec in "16 icon_16x16" "32 icon_16x16@2x" "32 icon_32x32" "64 icon_32x32@2x" \
		"128 icon_128x128" "256 icon_128x128@2x" "256 icon_256x256" "512 icon_256x256@2x" \
		"512 icon_512x512" "1024 icon_512x512@2x"; do
		set -- $spec
		sips -z "$1" "$1" packaging/macos/icon.png --out "$ICONSET/$2.png" >/dev/null
	done
	iconutil -c icns "$ICONSET" -o "$APP/Contents/Resources/AppIcon.icns"
fi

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
	<key>LSMinimumSystemVersion</key><string>13.0</string>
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
