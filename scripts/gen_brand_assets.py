#!/usr/bin/env python3
"""Generate deterministic Cyberdeck N-Dot C-arc vector brand assets (zero external deps)."""
import math
import pathlib

OUT = pathlib.Path(__file__).resolve().parent.parent / "assets" / "brand"
OUT.mkdir(parents=True, exist_ok=True)

OBSIDIAN = "#0A0A0A"
SURFACE = "#141414"
BORDER = "#2A2A2A"
INK = "#F4F4F4"
MUTED = "#9A9A9A"
PAPER = "#EFEFEC"
WHITE = "#FFFFFF"
CRIMSON = "#D71921"

DOT_FONT = {
    "C": ["01110", "10001", "10000", "10000", "10000", "10001", "01110"],
    "Y": ["10001", "10001", "01010", "00100", "00100", "00100", "00100"],
    "B": ["11110", "10001", "10001", "11110", "10001", "10001", "11110"],
    "E": ["11111", "10000", "10000", "11110", "10000", "10000", "11111"],
    "R": ["11110", "10001", "10001", "11110", "10100", "10010", "10001"],
    "D": ["11100", "10010", "10001", "10001", "10001", "10010", "11100"],
    "K": ["10001", "10010", "10100", "11000", "10100", "10010", "10001"],
    " ": ["00000", "00000", "00000", "00000", "00000", "00000", "00000"],
}


def c_arc_dots(cx: float, cy: float, radius: float, dot_r: float, count: int, fg: str, accent: str, core_r: float) -> str:
    parts = []
    # 276-degree arc opening to the right (-138 deg to +138 deg mirrored around 180 deg).
    start_deg = 42.0
    end_deg = 318.0
    for i in range(count):
        ang = math.radians(start_deg + (end_deg - start_deg) * (i / (count - 1)))
        x = cx + math.cos(ang) * radius
        y = cy + math.sin(ang) * radius
        parts.append(f'  <circle cx="{x:.1f}" cy="{y:.1f}" r="{dot_r:.1f}" fill="{fg}"/>')
    # Surgical live crimson dot centered inside the C mouth opening.
    parts.append(f'  <circle cx="{cx + radius * 0.22:.1f}" cy="{cy:.1f}" r="{core_r:.1f}" fill="{accent}"/>')
    return "\n".join(parts)


def wordmark_dots(text: str, ox: float, oy: float, pitch: float, dot_r: float, fg: str) -> str:
    parts = []
    for ci, ch in enumerate(text):
        g = DOT_FONT.get(ch, DOT_FONT[" "])
        for r in range(7):
            for c in range(5):
                if g[r][c] == "1":
                    x = ox + (ci * 6 + c) * pitch + pitch / 2.0
                    y = oy + r * pitch + pitch / 2.0
                    parts.append(f'  <circle cx="{x:.1f}" cy="{y:.1f}" r="{dot_r:.2f}" fill="{fg}"/>')
    return "\n".join(parts)


def write_mark(name: str, bg: str | None, border: str | None, fg: str, accent: str, size: int = 512, count: int = 13, radius: float = 148, dot_r: float = 22, core_r: float = 40, rx: int = 96) -> None:
    lines = [
        f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {size} {size}" width="{size}" height="{size}" role="img" aria-label="Cyberdeck logo mark">',
    ]
    if bg is not None:
        stroke = f' stroke="{border}" stroke-width="{max(2, size // 64)}"' if border else ""
        pad = max(1, size // 64)
        lines.append(f'  <rect x="{pad}" y="{pad}" width="{size - pad * 2}" height="{size - pad * 2}" rx="{rx}" fill="{bg}"{stroke}/>')
    lines.append(c_arc_dots(size / 2.0, size / 2.0, radius, dot_r, count, fg, accent, core_r))
    lines.append("</svg>\n")
    (OUT / name).write_text("\n".join(lines), encoding="utf-8")


def write_lockup(name: str, bg: str | None, fg: str, sub: str) -> None:
    w, h = 760, 160
    lines = [
        f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {w} {h}" width="{w}" height="{h}" role="img" aria-label="Cyberdeck logo lockup">',
    ]
    if bg:
        lines.append(f'  <rect width="{w}" height="{h}" rx="20" fill="{bg}"/>')
    lines.append(c_arc_dots(84, 80, 44, 6.8, 13, fg, CRIMSON, 12.5))
    lines.append(wordmark_dots("CYBERDECK", 170, 43, 10.6, 4.0, fg))
    lines.append(f'  <line x1="170" y1="128" x2="722" y2="128" stroke="{sub}" stroke-width="1" stroke-dasharray="4 4"/>')
    lines.append("</svg>\n")
    (OUT / name).write_text("\n".join(lines), encoding="utf-8")


def dot_wallpaper_pattern(pid: str, color: str, step: int = 24, r: float = 1.2) -> str:
    return (
        f'  <defs>\n'
        f'    <pattern id="{pid}" width="{step}" height="{step}" patternUnits="userSpaceOnUse">\n'
        f'      <circle cx="2" cy="2" r="{r}" fill="{color}"/>\n'
        f'    </pattern>\n'
        f'  </defs>'
    )


def write_banner() -> None:
    w, h = 1280, 360
    lines = [
        f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {w} {h}" width="{w}" height="{h}" role="img" aria-label="Cyberdeck GitHub banner">',
        dot_wallpaper_pattern("dots", "#1F1F1F", 24, 1.2),
        f'  <rect width="{w}" height="{h}" fill="{OBSIDIAN}"/>',
        f'  <rect width="{w}" height="{h}" fill="url(#dots)"/>',
        f'  <rect x="24" y="24" width="{w - 48}" height="{h - 48}" rx="24" fill="none" stroke="{BORDER}" stroke-width="1.5"/>',
        # Registration dots
        f'  <circle cx="52" cy="52" r="4" fill="{CRIMSON}"/>',
        f'  <circle cx="{w - 52}" cy="52" r="4" fill="{BORDER}"/>',
        f'  <circle cx="52" cy="{h - 52}" r="4" fill="{BORDER}"/>',
        f'  <circle cx="{w - 52}" cy="{h - 52}" r="4" fill="{BORDER}"/>',
        # Left N-Dot C-arc emblem
        c_arc_dots(196, 180, 78, 11.5, 13, INK, CRIMSON, 21),
        # Subtle vertical dashed separator
        f'  <line x1="336" y1="74" x2="336" y2="286" stroke="{BORDER}" stroke-width="1.5" stroke-dasharray="6 6"/>',
        # Wordmark
        wordmark_dots("CYBERDECK", 386, 98, 13.5, 5.1, INK),
        f'  <text x="386" y="228" font-family="ui-monospace, Menlo, Consolas, monospace" font-size="18" letter-spacing="2" fill="{MUTED}">ZERO-BLOAT DESKTOP COMPANION DECK // TELEMETRY // E-INK // MCP</text>',
        f'  <line x1="386" y1="252" x2="1186" y2="252" stroke="{BORDER}" stroke-width="1" stroke-dasharray="5 5"/>',
    ]
    badges = ["CGO_ENABLED=0", "ES5 + MODERN", "5 THEMES", "TOFU TLS", "MIT"]
    bx = 386
    for idx, label in enumerate(badges):
        bw = max(92, len(label) * 10 + 30)
        bcol = CRIMSON if idx == 0 else BORDER
        lines.append(f'  <rect x="{bx}" y="270" width="{bw}" height="32" rx="16" fill="{SURFACE}" stroke="{bcol}" stroke-width="1.2"/>')
        lines.append(f'  <text x="{bx + bw / 2:.1f}" y="291" text-anchor="middle" font-family="ui-monospace, Menlo, Consolas, monospace" font-size="12" font-weight="700" letter-spacing="1.2" fill="{INK}">{label}</text>')
        bx += bw + 12
    lines.append("</svg>\n")
    (OUT / "github-banner.svg").write_text("\n".join(lines), encoding="utf-8")


def write_social_og() -> None:
    w, h = 1200, 630
    lines = [
        f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {w} {h}" width="{w}" height="{h}" role="img" aria-label="Cyberdeck Open Graph social preview">',
        dot_wallpaper_pattern("ogdots", "#1D1D1D", 24, 1.3),
        f'  <rect width="{w}" height="{h}" fill="{OBSIDIAN}"/>',
        f'  <rect width="{w}" height="{h}" fill="url(#ogdots)"/>',
        f'  <rect x="40" y="40" width="{w - 80}" height="{h - 80}" rx="28" fill="none" stroke="{BORDER}" stroke-width="2"/>',
        # Top status row
        f'  <circle cx="88" cy="92" r="7" fill="{CRIMSON}"/>',
        f'  <text x="108" y="98" font-family="ui-monospace, Menlo, Consolas, monospace" font-size="16" font-weight="700" letter-spacing="3" fill="{MUTED}">V1.0 // SINGLE PURE-GO BINARY</text>',
        f'  <text x="1112" y="98" text-anchor="end" font-family="ui-monospace, Menlo, Consolas, monospace" font-size="16" letter-spacing="2" fill="{MUTED}">MIT LICENSE</text>',
        f'  <line x1="80" y1="126" x2="1120" y2="126" stroke="{BORDER}" stroke-width="1.5" stroke-dasharray="6 6"/>',
        # Center-left mark + right wordmark + decorative 24-tick radial ring
        c_arc_dots(206, 308, 92, 13.5, 13, INK, CRIMSON, 25),
        wordmark_dots("CYBERDECK", 360, 224, 14.2, 5.4, INK),
        f'  <text x="360" y="368" font-family="ui-monospace, Menlo, Consolas, monospace" font-size="22" letter-spacing="1.5" fill="{MUTED}">Every screen becomes a tactile</text>',
        f'  <text x="360" y="400" font-family="ui-monospace, Menlo, Consolas, monospace" font-size="22" letter-spacing="1.5" fill="{INK}">hardware control deck.</text>',
        # Bottom specs bar
        f'  <line x1="80" y1="478" x2="1120" y2="478" stroke="{BORDER}" stroke-width="1.5" stroke-dasharray="6 6"/>',
    ]
    # 20-dot decorative bar
    for i in range(20):
        col = CRIMSON if i >= 16 else (INK if i < 12 else "#2A2A2A")
        lines.append(f'  <circle cx="{96 + i * 24}" cy="526" r="6" fill="{col}"/>')
    lines.append(f'  <text x="1112" y="532" text-anchor="end" font-family="ui-monospace, Menlo, Consolas, monospace" font-size="16" font-weight="700" letter-spacing="2" fill="{INK}">ANDROID 4.4+  //  IOS 9+  //  E-INK  //  LINUX · WIN · MAC</text>')
    lines.append("</svg>\n")
    (OUT / "social-og.svg").write_text("\n".join(lines), encoding="utf-8")


if __name__ == "__main__":
    write_mark("cyberdeck-mark.svg", OBSIDIAN, BORDER, INK, CRIMSON, 512, 13, 148, 22, 40, 96)
    write_mark("cyberdeck-mark-light.svg", WHITE, "#CFCFC9", OBSIDIAN, CRIMSON, 512, 13, 148, 22, 40, 96)
    write_mark("cyberdeck-mark-mono.svg", None, None, "currentColor", "currentColor", 512, 13, 152, 23, 38, 0)
    write_mark("favicon.svg", OBSIDIAN, BORDER, INK, CRIMSON, 32, 9, 9.2, 1.9, 3.1, 6)
    write_lockup("cyberdeck-lockup-dark.svg", OBSIDIAN, INK, BORDER)
    write_lockup("cyberdeck-lockup-light.svg", PAPER, OBSIDIAN, "#B8B8B0")
    write_banner()
    write_social_og()
    print("Generated brand SVG suite in", OUT)
