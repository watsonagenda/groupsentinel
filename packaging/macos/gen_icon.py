#!/usr/bin/env python3
"""Generate the 1024x1024 Qunshao app icon with only the Python standard library.

The canvas follows Apple's icon grid: transparent 1024px square, with an
824px rounded-square content field centered at (512, 512). The artwork uses
layered gradients, a glass rim, and a chat/radar mark so it remains legible at
small Dock and Finder sizes.
"""

import math
import struct
import sys
import zlib
from pathlib import Path


SIZE = 1024
WHITE = (255, 255, 255)


def clamp(value, low=0.0, high=1.0):
    return low if value < low else high if value > high else value


def smoothstep(edge0, edge1, value):
    if edge0 == edge1:
        return 0.0 if value < edge0 else 1.0
    t = clamp((value - edge0) / (edge1 - edge0))
    return t * t * (3.0 - 2.0 * t)


def mix(a, b, amount):
    amount = clamp(amount)
    return tuple(a[i] + (b[i] - a[i]) * amount for i in range(3))


def with_alpha(rgb, alpha):
    return (rgb[0], rgb[1], rgb[2], int(round(clamp(alpha) * 255)))


def over(dst, src):
    """Alpha-composite an RGBA source over an RGBA destination."""
    sr, sg, sb, sa8 = src
    dr, dg, db, da8 = dst
    sa = sa8 / 255.0
    da = da8 / 255.0
    out_a = sa + da * (1.0 - sa)
    if out_a <= 0:
        return (0, 0, 0, 0)
    out = [
        int(round((src[i] * sa + dst[i] * da * (1.0 - sa)) / out_a))
        for i in range(3)
    ]
    return (out[0], out[1], out[2], int(round(out_a * 255)))


def rounded_rect_sdf(x, y, x0, y0, x1, y1, radius):
    """Signed distance to a rounded rectangle; negative values are inside."""
    half_w = (x1 - x0) * 0.5
    half_h = (y1 - y0) * 0.5
    qx = abs(x - (x0 + half_w)) - (half_w - radius)
    qy = abs(y - (y0 + half_h)) - (half_h - radius)
    outside = math.hypot(max(qx, 0.0), max(qy, 0.0))
    return outside + min(max(qx, qy), 0.0) - radius


def coverage(sdf, feather=1.0):
    return 1.0 - smoothstep(-feather * 0.5, feather * 0.5, sdf)


def segment_distance(x, y, ax, ay, bx, by):
    vx = bx - ax
    vy = by - ay
    length_sq = vx * vx + vy * vy
    if length_sq == 0:
        return math.hypot(x - ax, y - ay)
    t = clamp(((x - ax) * vx + (y - ay) * vy) / length_sq)
    return math.hypot(x - (ax + t * vx), y - (ay + t * vy))


def triangle_sdf(x, y, a, b, c):
    """Approximate signed distance to a convex triangle."""
    points = ((a, b), (b, c), (c, a))
    crosses = []
    distance = float("inf")
    for p, q in points:
        distance = min(distance, segment_distance(x, y, p[0], p[1], q[0], q[1]))
        crosses.append(
            (q[0] - p[0]) * (y - p[1]) - (q[1] - p[1]) * (x - p[0])
        )
    inside = all(value >= 0 for value in crosses) or all(
        value <= 0 for value in crosses
    )
    return -distance if inside else distance


def ring_coverage(distance, radius, width):
    delta = abs(distance - radius) - width
    return coverage(delta, 1.4)


def row_gloss(x, y):
    """Soft upper-left reflection clipped by the bubble shape."""
    ellipse = ((x - 390.0) / 245.0) ** 2 + ((y - 330.0) / 92.0) ** 2
    return clamp(1.0 - ellipse) * 0.72


def write_png(path, pixels):
    def chunk(tag, data):
        return (
            struct.pack(">I", len(data))
            + tag
            + data
            + struct.pack(">I", zlib.crc32(tag + data) & 0xFFFFFFFF)
        )

    raw = b"".join(
        b"\x00" + bytes(pixels[y * SIZE * 4 : (y + 1) * SIZE * 4])
        for y in range(SIZE)
    )
    png = (
        b"\x89PNG\r\n\x1a\n"
        + chunk(
            b"IHDR",
            struct.pack(">IIBBBBB", SIZE, SIZE, 8, 6, 0, 0, 0),
        )
        + chunk(b"IDAT", zlib.compress(raw, 9))
        + chunk(b"IEND", b"")
    )
    path.write_bytes(png)


def build_icon():
    pixels = bytearray(SIZE * SIZE * 4)
    bubble_a = (312, 586)
    bubble_b = (444, 630)
    bubble_c = (304, 758)

    for y in range(SIZE):
        y_norm = clamp((y - 100.0) / 824.0)
        for x in range(SIZE):
            pixel = (0, 0, 0, 0)
            body_sdf = rounded_rect_sdf(x + 0.5, y + 0.5, 101, 101, 923, 923, 187)
            body_cov = coverage(body_sdf, 1.2)

            if body_cov > 0:
                top = (7, 35, 70)
                middle = (6, 92, 135)
                bottom = (7, 168, 178)
                if y_norm < 0.58:
                    base = mix(top, middle, smoothstep(0.0, 0.58, y_norm))
                else:
                    base = mix(
                        middle, bottom, smoothstep(0.58, 1.0, y_norm)
                    )

                # A cool diagonal refraction band keeps the glass from reading
                # as a flat one-color gradient.
                diagonal = (x * 0.78 + y * 0.22 - 160.0) / 764.0
                band = smoothstep(0.0, 0.24, diagonal) * (
                    1.0 - smoothstep(0.56, 0.96, diagonal)
                )
                base = mix(base, (20, 208, 205), 0.20 * band)

                glow_x = clamp(1.0 - abs(x - 315.0) / 390.0)
                glow_y = clamp(1.0 - abs(y - 225.0) / 330.0)
                base = mix(base, WHITE, 0.19 * glow_x * glow_y)

                lower_ao = smoothstep(0.62, 1.0, y_norm) * 0.23
                base = mix(base, (2, 22, 48), lower_ao)
                pixel = over(pixel, with_alpha(base, body_cov))

                rim_outer = body_cov
                rim_inner = coverage(body_sdf + 4.0, 1.2)
                rim = max(0.0, rim_outer - rim_inner)
                rim_light = clamp(1.0 - (x + y - 180.0) / 1240.0)
                pixel = over(
                    pixel,
                    with_alpha(
                        mix((80, 236, 232), WHITE, rim_light),
                        0.78 * rim * (0.40 + 0.60 * rim_light),
                    ),
                )

                inner_line = ring_coverage(body_sdf, -11.0, 0.75)
                pixel = over(pixel, with_alpha((179, 255, 249), 0.13 * inner_line))

            bubble_sdf = min(
                rounded_rect_sdf(x + 0.5, y + 0.5, 242, 270, 782, 650, 108),
                triangle_sdf(
                    x + 0.5,
                    y + 0.5,
                    bubble_a,
                    bubble_b,
                    bubble_c,
                ),
            )
            bubble_cov = coverage(bubble_sdf, 1.2)
            if bubble_cov > 0:
                bubble_t = clamp((y - 270.0) / 380.0)
                bubble_color = mix((238, 255, 255), (83, 239, 229), bubble_t)
                bubble_alpha = 0.32 - bubble_t * 0.12
                pixel = over(pixel, with_alpha(bubble_color, bubble_alpha * bubble_cov))

                bubble_border = max(
                    0.0,
                    bubble_cov - coverage(bubble_sdf + 3.1, 1.2),
                )
                pixel = over(
                    pixel,
                    with_alpha(WHITE, 0.75 * bubble_border),
                )

                bubble_gloss = row_gloss(x, y)
                pixel = over(
                    pixel,
                    with_alpha(WHITE, 0.26 * bubble_gloss * bubble_cov),
                )

            # Radar inside the speech bubble: three rings, a sweep, and four
            # nodes form a compact sentinel mark that survives 16px rendering.
            radar_x = x + 0.5 - 512.0
            radar_y = y + 0.5 - 458.0
            radar_dist = math.hypot(radar_x, radar_y)
            if radar_dist < 184.0:
                for radius, alpha in ((58.0, 0.48), (108.0, 0.34), (158.0, 0.24)):
                    ring = ring_coverage(radar_dist, radius, 1.45)
                    pixel = over(pixel, with_alpha(WHITE, alpha * ring))

                angle = math.atan2(radar_y, radar_x)
                sweep = (
                    smoothstep(-1.12, -0.98, angle)
                    * (1.0 - smoothstep(-0.30, -0.16, angle))
                    * (1.0 - smoothstep(145.0, 158.0, radar_dist))
                    * smoothstep(14.0, 28.0, radar_dist)
                )
                pixel = over(pixel, with_alpha((111, 255, 242), 0.32 * sweep))

            for node_x, node_y, node_radius in (
                (512, 458, 7),
                (512, 350, 6),
                (620, 458, 6),
                (446, 535, 5),
            ):
                node_sdf = math.hypot(x + 0.5 - node_x, y + 0.5 - node_y) - node_radius
                node_cov = coverage(node_sdf, 1.2)
                if node_cov > 0:
                    pixel = over(pixel, with_alpha(WHITE, 0.94 * node_cov))
                    node_glow = coverage(node_sdf - 5.0, 8.0)
                    pixel = over(
                        pixel,
                        with_alpha((96, 255, 240), 0.13 * node_glow),
                    )

            i = (y * SIZE + x) * 4
            pixels[i : i + 4] = bytes(pixel)

    return pixels


def main():
    output = (
        Path(sys.argv[1])
        if len(sys.argv) > 1
        else Path(__file__).resolve().with_name("icon.png")
    )
    output.parent.mkdir(parents=True, exist_ok=True)
    pixels = build_icon()
    write_png(output, pixels)
    print(f"wrote {output} ({output.stat().st_size} bytes)")


if __name__ == "__main__":
    main()
