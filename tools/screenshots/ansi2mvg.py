"""Converts the colored terminal output of dynamotd to an ImageMagick drawing (MVG),
in the style of the macOS Terminal with the Monaco font.

Usage: ansi2mvg.py <input> <output> [<title> <subtitle>]
With the title and subtitle it draws a social preview image instead of a screenshot."""

import os
import re
import sys

COLORS = {"34": "#2E43C0", "32": "#57BF38", "33": "#C7C43F", "31": "#D7473D", None: "#DCDCDC"}
BACKGROUND = "#15191E"
FONT = os.environ.get("SCREENSHOTS_FONT", "/System/Library/Fonts/Monaco.ttf")
POINTSIZE, CHAR_WIDTH, LINE_HEIGHT, ASCENT, PADDING = 36, 22.1, 44, 33, 24

ansi_path, mvg_path = sys.argv[1], sys.argv[2]
lines = open(ansi_path, encoding="utf-8").read().rstrip("\n").split("\n")

def segments(line):
    """yields (column, text, color) for each run of text in one color"""
    column, color = 0, None
    for part in re.split(r"(\x1b\[[0-9;]*m)", line):
        match = re.fullmatch(r"\x1b\[([0-9;]*)m", part)
        if match:
            color = None if match.group(1) in ("0", "") else match.group(1)
        elif part:
            yield column, part, color
            column += len(part)

def escape(text):
    return text.replace("\\", "\\\\").replace("'", "\\'")

def draw_lines(left, top, point_size, line_height):
    """draws the lines starting at the given position"""
    scale = point_size / POINTSIZE
    yield f"font-size {point_size}"
    for row, line in enumerate(lines):
        y = top + row * line_height + ASCENT * scale
        for column, text, color in segments(line):
            yield f"fill '{COLORS[color]}'"
            yield f"text {left + column * CHAR_WIDTH * scale:.1f},{y:.1f} '{escape(text)}'"

def start(width, height, background):
    return [f"viewbox 0 0 {width} {height}", f"fill '{background}'", f"rectangle 0,0 {width},{height}",
            f"font '{FONT}'", "text-antialias 1"]

def screenshot():
    height = len(lines) * LINE_HEIGHT + 2 * PADDING - (LINE_HEIGHT - ASCENT) // 2
    return start(int(text_width + 2 * PADDING), height, BACKGROUND) + list(draw_lines(PADDING, PADDING, POINTSIZE, LINE_HEIGHT))

def social_preview(title, subtitle):
    """an image in the size recommended by GitHub, with a header and the lines as big as possible below it"""
    width, height, margin, header, padding = 1280, 640, 40, 180, 28
    subtitle_size = min(32, (width - 2 * margin) / (len(subtitle) * CHAR_WIDTH / POINTSIZE))
    mvg = start(width, height, "#0A0C0F")
    for i, color in enumerate(("31", "33", "32")):
        x = margin + 20 + i * 48
        mvg += [f"fill '{COLORS[color]}'", f"circle {x},74 {x + 17},74"]
    mvg += ["fill '#FFFFFF'", "font-size 64", f"text {margin + 160},96 '{escape(title)}'",
            f"fill '{COLORS[None]}'", f"font-size {subtitle_size:.1f}", f"text {margin},156 '{escape(subtitle)}'",
            f"fill '{BACKGROUND}'", f"roundrectangle {margin},{header + 10} {width - margin},{height - margin} 14,14"]
    box_width, box_height = width - 2 * margin - 2 * padding, height - margin - header - 10 - 2 * padding
    point_size = POINTSIZE * min(box_width / text_width, box_height / (len(lines) * LINE_HEIGHT))
    line_height = box_height / len(lines)
    top = header + 10 + padding + (line_height - LINE_HEIGHT * point_size / POINTSIZE) / 2
    return mvg + list(draw_lines(margin + padding, top, point_size, line_height))

text_width = max(sum(len(t) for _, t, _ in segments(l)) for l in lines) * CHAR_WIDTH
mvg = social_preview(*sys.argv[3:5]) if len(sys.argv) > 3 else screenshot()
open(mvg_path, "w").write("\n".join(mvg) + "\n")
