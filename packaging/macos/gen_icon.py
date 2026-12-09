#!/usr/bin/env python3
"""生成 packaging/macos/icon.png（1024×1024，群哨应用图标）。

纯标准库（zlib/struct），可在任何装有 python3 的机器上重跑：
    python3 -I packaging/macos/gen_icon.py
图案：蓝渐变圆角方块 + 白色气泡 + 三个蓝点。
"""
import struct
import zlib


def lerp(a, b, t):
    return tuple(int(round(a[i] + (b[i] - a[i]) * t)) for i in range(3))


def rounded_rect_cov(x, y, x0, y0, x1, y1, r):
    """返回像素中心落在圆角矩形内的覆盖率（1px 边缘抗锯齿）。"""
    dx = max(x0 + r - x, 0, x - (x1 - r))
    dy = max(y0 + r - y, 0, y - (y1 - r))
    dist = (dx * dx + dy * dy) ** 0.5 - r
    return 0.0 if dist >= 0.5 else 1.0 if dist <= -0.5 else 0.5 - dist


def circle_cov(x, y, cx, cy, r):
    dist = ((x - cx) ** 2 + (y - cy) ** 2) ** 0.5 - r
    return 0.0 if dist >= 0.5 else 1.0 if dist <= -0.5 else 0.5 - dist


def tri_cov(x, y, ax, ay, bx, by, cx, cy):
    """三角形覆盖率（质心法，接受部分重叠）。"""
    def edge(px, py, qx, qy):
        return (qx - px) * (y - py) - (qy - py) * (x - px)
    e0 = edge(ax, ay, bx, by)
    e1 = edge(bx, by, cx, cy)
    e2 = edge(cx, cy, ax, ay)
    if (e0 >= 0 and e1 >= 0 and e2 >= 0) or (e0 <= 0 and e1 <= 0 and e2 <= 0):
        return 1.0
    return 0.0


def over(dst, src, cov):
    """把不透明度 cov 的 src（RGBA）叠到 dst 上。"""
    if cov <= 0:
        return dst
    r, g, b, a = dst
    sa = src[3] / 255.0 * cov
    out_a = sa + a / 255.0 * (1 - sa)
    if out_a <= 0:
        return (0, 0, 0, 0)
    out = []
    for i in range(3):
        out.append(int(round((src[i] * sa + (dst[i]) * (a / 255.0) * (1 - sa)) / out_a)))
    return (out[0], out[1], out[2], int(round(out_a * 255)))


SIZE = 1024
TOP = (59, 130, 246)      # 上：亮蓝
BOTTOM = (29, 78, 216)    # 下：深蓝
WHITE = (255, 255, 255, 255)
DOT = (37, 99, 235, 255)  # 气泡里的点

px = bytearray(SIZE * SIZE * 4)
for y in range(SIZE):
    bg = lerp(TOP, BOTTOM, y / (SIZE - 1))
    for x in range(SIZE):
        c = (0, 0, 0, 0)
        cov = rounded_rect_cov(x + 0.5, y + 0.5, 24, 24, 1000, 1000, 225)
        if cov > 0:
            c = over(c, bg + (255,), cov)
            # 白色气泡
            bub = rounded_rect_cov(x + 0.5, y + 0.5, 232, 300, 792, 630, 120)
            if bub > 0:
                c = over(c, WHITE, bub)
            # 左下角的小尾巴（先叠在气泡上，再和气泡一起被背景覆盖关系处理）
            tail = tri_cov(x + 0.5, y + 0.5, 300, 560, 430, 560, 300, 800)
            if tail > 0:
                c = over(c, WHITE, tail)
            # 三个点
            for cx in (398, 512, 626):
                d = circle_cov(x + 0.5, y + 0.5, cx, 465, 36)
                if d > 0:
                    c = over(c, DOT, d)
        i = (y * SIZE + x) * 4
        px[i:i + 4] = bytes(c)


def chunk(tag, data):
    return (
        struct.pack(">I", len(data))
        + tag
        + data
        + struct.pack(">I", zlib.crc32(tag + data) & 0xFFFFFFFF)
    )


raw = b"".join(b"\x00" + bytes(px[y * SIZE * 4:(y + 1) * SIZE * 4]) for y in range(SIZE))
png = (
    b"\x89PNG\r\n\x1a\n"
    + chunk(b"IHDR", struct.pack(">IIBBBBB", SIZE, SIZE, 8, 6, 0, 0, 0))
    + chunk(b"IDAT", zlib.compress(raw, 9))
    + chunk(b"IEND", b"")
)
with open("packaging/macos/icon.png", "wb") as f:
    f.write(png)
print("wrote packaging/macos/icon.png", len(png), "bytes")
