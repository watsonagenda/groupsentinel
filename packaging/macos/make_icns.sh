#!/bin/sh
# Convert the canonical 1024x1024 PNG into an AppIcon.icns bundle.
set -eu

SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
SOURCE="${1:-$SCRIPT_DIR/icon.png}"
OUTPUT="${2:?用法: make_icns.sh [输入.png] <输出.icns>}"

[ -s "$SOURCE" ] || {
	echo "找不到应用图标源文件：$SOURCE" >&2
	exit 1
}
command -v sips >/dev/null 2>&1 || {
	echo "找不到 sips（需要 macOS 命令）" >&2
	exit 1
}
command -v iconutil >/dev/null 2>&1 || {
	echo "找不到 iconutil（需要 macOS 命令）" >&2
	exit 1
}

WIDTH="$(sips -g pixelWidth "$SOURCE" | awk '/pixelWidth:/ {print $2}')"
HEIGHT="$(sips -g pixelHeight "$SOURCE" | awk '/pixelHeight:/ {print $2}')"
[ "$WIDTH" = "1024" ] && [ "$HEIGHT" = "1024" ] || {
	echo "应用图标必须是 1024x1024，实际 ${WIDTH}x${HEIGHT}：$SOURCE" >&2
	exit 1
}

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/qunshao-icon.XXXXXX")"
trap 'rm -rf "$TMP_DIR"' EXIT HUP INT TERM
ICONSET="$TMP_DIR/AppIcon.iconset"
mkdir -p "$ICONSET"

for spec in \
	"16 icon_16x16" \
	"32 icon_16x16@2x" \
	"32 icon_32x32" \
	"64 icon_32x32@2x" \
	"128 icon_128x128" \
	"256 icon_128x128@2x" \
	"256 icon_256x256" \
	"512 icon_256x256@2x" \
	"512 icon_512x512" \
	"1024 icon_512x512@2x"; do
	set -- $spec
	sips -z "$1" "$1" "$SOURCE" --out "$ICONSET/$2.png" >/dev/null
done

mkdir -p "$(dirname "$OUTPUT")"
iconutil -c icns "$ICONSET" -o "$OUTPUT"
[ -s "$OUTPUT" ] || {
	echo "生成的 icns 为空：$OUTPUT" >&2
	exit 1
}
echo "已生成：$OUTPUT"
