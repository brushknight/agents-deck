#!/usr/bin/env python3
"""Render ESP32-P4 device screenshots for docs/devices.md and README.md.

Usage (from the repository root, Python with Pillow):

    python3 firmware/devices/p4-common/tools/render_overview.py

Reads the sample fleet in docs/fixtures/state.json and renders the LVGL 9
4x4 grid and detail card screens for both ESP32-P4 targets into
docs/images/devices/ with rounded glass corners on a transparent background.
"""
import json
from pathlib import Path

from PIL import Image, ImageDraw, ImageFont

TOOLS_DIR = Path(__file__).resolve().parent
ROOT = TOOLS_DIR.parent.parent.parent.parent
FIXTURE = ROOT / "docs/fixtures/state.json"
DEST = ROOT / "docs/images/devices"

# Palette from ui_deck.c
C_BG = (0x0A, 0x0A, 0x0A, 255)
C_PANEL = (0x14, 0x14, 0x12, 255)
C_EMPTY = (0x0B, 0x0B, 0x0B, 255)
C_LINE = (0x26, 0x26, 0x22, 255)
C_INK = (0xE8, 0xE4, 0xDC, 255)
C_DIM = (0x7A, 0x77, 0x6F, 255)
C_ACCENT = (0xFF, 0x4D, 0x00, 255)
C_GREEN = (0x30, 0xA4, 0x6C, 255)
C_RED = (0xE5, 0x48, 0x4D, 255)
C_AMBER = (0xD9, 0xA5, 0x20, 255)
C_BLUE = (0x3B, 0x82, 0xF6, 255)


def load_font(size: int, bold: bool = False) -> ImageFont.ImageFont:
    candidates = [
        "/System/Library/Fonts/Supplemental/Arial Bold.ttf" if bold else "/System/Library/Fonts/Supplemental/Arial.ttf",
        "/System/Library/Fonts/Helvetica.ttc",
        "/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf" if bold else "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
    ]
    for path in candidates:
        if Path(path).exists():
            try:
                return ImageFont.truetype(path, size)
            except OSError:
                pass
    return ImageFont.load_default()


def status_color(agent: dict):
    st = agent.get("status", "")
    if st == "waiting":
        return C_ACCENT
    if st == "error":
        return C_RED
    if st == "running":
        return C_GREEN
    if st == "starting":
        return C_BLUE
    if st == "idle":
        return C_AMBER if agent.get("unseen") else C_DIM
    return C_DIM


def status_word(agent: dict, short: bool) -> str:
    st = agent.get("status", "")
    if short:
        return {
            "waiting": "WAIT",
            "error": "ERR",
            "running": "RUN",
            "starting": "BOOT",
            "idle": "NEW" if agent.get("unseen") else "IDLE",
        }.get(st, "IDLE")
    return {
        "waiting": "NEEDS YOU",
        "error": "ERROR",
        "running": "WORKING",
        "starting": "STARTING",
        "idle": "UNSEEN" if agent.get("unseen") else "IDLE",
    }.get(st, "IDLE")


def meta_text(agent: dict) -> str:
    st = agent.get("status", "")
    w = agent.get("waiting") or {}
    if st == "waiting" and w.get("question"):
        return w["question"]
    act = agent.get("activity") or {}
    if st == "running" and act.get("tool"):
        return f"{act['tool']}: {act['detail']}" if act.get("detail") else act["tool"]
    if agent.get("aiTitle"):
        return agent["aiTitle"]
    return agent.get("folder", "")


def rounded_mask(size: tuple[int, int], radius: int) -> Image.Image:
    s = 4
    m = Image.new("L", (size[0] * s, size[1] * s), 0)
    d = ImageDraw.Draw(m)
    d.rounded_rectangle((0, 0, size[0] * s - 1, size[1] * s - 1), radius=radius * s, fill=255)
    return m.resize(size, Image.Resampling.LANCZOS)


def clip_text(draw: ImageDraw.ImageDraw, text: str, font, max_w: int) -> str:
    if draw.textlength(text, font=font) <= max_w:
        return text
    while len(text) > 1 and draw.textlength(text + "...", font=font) > max_w:
        text = text[:-1]
    return text + "..."


def render_grid(agents: list[dict], w: int, h: int, header_h: int, gap: int, short: bool, radius: int) -> Image.Image:
    img = Image.new("RGBA", (w, h), C_BG)
    d = ImageDraw.Draw(img)

    # Header
    d.rectangle((0, 0, w - 1, header_h - 1), fill=C_PANEL)
    d.line((0, header_h - 1, w - 1, header_h - 1), fill=C_LINE, width=1)

    dot_r = 6 if not short else 5
    dot_x = 20 if not short else 14
    dot_y = header_h // 2
    d.ellipse((dot_x - dot_r, dot_y - dot_r, dot_x + dot_r, dot_y + dot_r), fill=C_GREEN)

    f_head = load_font(18 if not short else 14, bold=True)
    f_sub = load_font(16 if not short else 13, bold=False)
    d.text((dot_x + dot_r + 10, dot_y), "AGENTS DECK", fill=C_INK, font=f_head, anchor="lm")

    running = sum(1 for a in agents if a.get("status") == "running")
    waiting = sum(1 for a in agents if a.get("status") == "waiting")
    counts = f"{len(agents)} agents  |  {running} working  |  {waiting} needs you"
    d.text((w - (20 if not short else 14), dot_y), counts, fill=C_DIM, font=f_sub, anchor="rm")

    # 4x4 grid
    cols, rows = 4, 4
    tile_w = (w - gap * (cols + 1)) // cols
    tile_h = (h - header_h - gap * (rows + 1)) // rows
    by_slot = {int(a["slot"]): a for a in agents if 0 <= int(a.get("slot", -1)) < 16}

    f_slot = load_font(14 if not short else 12, bold=False)
    f_badge = load_font(13 if not short else 11, bold=True)
    f_title = load_font(20 if not short else 15, bold=True)
    f_meta = load_font(15 if not short else 12, bold=False)

    for idx in range(16):
        col = idx % cols
        row = idx // cols
        x0 = gap + col * (tile_w + gap)
        y0 = header_h + gap + row * (tile_h + gap)
        x1 = x0 + tile_w - 1
        y1 = y0 + tile_h - 1

        a = by_slot.get(idx)
        if not a:
            d.rounded_rectangle((x0, y0, x1, y1), radius=10, fill=C_EMPTY, outline=C_LINE, width=1)
            d.text((x0 + 12, y0 + 10), str(idx + 1), fill=C_DIM, font=f_slot)
            continue

        sc = status_color(a)
        is_wait = a.get("status") == "waiting"
        d.rounded_rectangle(
            (x0, y0, x1, y1),
            radius=10,
            fill=C_PANEL,
            outline=sc if is_wait else C_LINE,
            width=2 if is_wait else 1,
        )
        # Left status stripe
        d.rounded_rectangle((x0 + 2, y0 + 4, x0 + 6, y1 - 4), radius=2, fill=sc)

        pad_l = 16 if not short else 12
        d.text((x0 + pad_l, y0 + 10), str(idx + 1), fill=C_DIM, font=f_slot)
        d.text((x1 - 10, y0 + 10), status_word(a, short), fill=sc, font=f_badge, anchor="ra")

        title = clip_text(d, a.get("title", ""), f_title, tile_w - pad_l - 12)
        d.text((x0 + pad_l, y0 + (40 if not short else 34)), title, fill=C_INK, font=f_title)

        meta = clip_text(d, meta_text(a), f_meta, tile_w - pad_l - 12)
        d.text((x0 + pad_l, y0 + (74 if not short else 60)), meta, fill=C_DIM, font=f_meta)

        ctx = a.get("context") or {}
        if ctx.get("window", 0) > 0:
            pct = max(0, min(100, round(ctx["used"] * 100 / ctx["window"])))
            bx0, by0 = x0 + pad_l, y1 - 16
            bx1, by1 = x1 - 10, y1 - 10
            d.rounded_rectangle((bx0, by0, bx1, by1), radius=3, fill=C_LINE)
            fill_w = max(4, int((bx1 - bx0) * pct / 100))
            d.rounded_rectangle((bx0, by0, bx0 + fill_w, by1), radius=3, fill=sc)

    img.putalpha(rounded_mask((w, h), radius))
    return img


def render_card(agent: dict, w: int, h: int, radius: int) -> Image.Image:
    img = Image.new("RGBA", (w, h), C_BG)
    d = ImageDraw.Draw(img)
    pad = 24 if w > 800 else 18
    compact = w <= 800

    f_btn = load_font(18 if not compact else 15, bold=True)
    f_title = load_font(34 if not compact else 24, bold=True)
    f_sub = load_font(19 if not compact else 15, bold=False)
    f_stat = load_font(22 if not compact else 18, bold=True)
    f_body = load_font(20 if not compact else 16, bold=False)

    btn_h = 46 if not compact else 38
    d.rounded_rectangle((pad, pad, pad + 110, pad + btn_h), radius=8, fill=C_PANEL, outline=C_LINE, width=1)
    d.text((pad + 55, pad + btn_h // 2), "< Grid", fill=C_INK, font=f_btn, anchor="mm")

    d.rounded_rectangle((w - pad - 130, pad, w - pad, pad + btn_h), radius=8, fill=C_RED, outline=C_LINE, width=1)
    d.text((w - pad - 65, pad + btn_h // 2), "Interrupt", fill=C_INK, font=f_btn, anchor="mm")

    d.rounded_rectangle((w - pad - 255, pad, w - pad - 142, pad + btn_h), radius=8, fill=C_PANEL, outline=C_LINE, width=1)
    d.text((w - pad - 198, pad + btn_h // 2), "Focus", fill=C_INK, font=f_btn, anchor="mm")

    y = pad + btn_h + 20
    d.text((pad, y), agent.get("title", ""), fill=C_INK, font=f_title)
    y += 46 if not compact else 34
    sub = f"{agent.get('modelLabel', 'claude')}  |  {agent.get('branch', 'main')}  |  {agent.get('folder', '')}"
    d.text((pad, y), sub, fill=C_DIM, font=f_sub)
    y += 38 if not compact else 30
    d.text((pad, y), status_word(agent, False), fill=status_color(agent), font=f_stat)
    y += 36 if not compact else 28

    ctx = agent.get("context") or {}
    pct = round(ctx["used"] * 100 / ctx["window"]) if ctx.get("window") else 0
    ctx_line = f"Context {pct}%  |  Turns {agent.get('turns', 0)}  |  ${agent.get('costUsd', 0):.2f}"
    d.text((pad, y), ctx_line, fill=C_DIM, font=f_sub)
    y += 38 if not compact else 30

    box_h = h - y - pad - (88 if not compact else 72)
    d.rounded_rectangle((pad, y, w - pad, y + box_h), radius=10, fill=C_PANEL, outline=C_LINE, width=1)

    w_info = agent.get("waiting") or {}
    detail = w_info.get("question") or agent.get("lastPrompt", "")
    words = detail.split()
    lines, cur = [], ""
    max_w = w - 2 * pad - 36
    for word in words:
        test = f"{cur} {word}".strip()
        if d.textlength(test, font=f_body) <= max_w:
            cur = test
        else:
            if cur:
                lines.append(cur)
            cur = word
    if cur:
        lines.append(cur)

    ty = y + 20
    for line in lines[:7]:
        d.text((pad + 18, ty), line, fill=C_INK, font=f_body)
        ty += 28 if not compact else 24

    opts = w_info.get("options") or []
    oy = y + box_h + 18
    ox = pad
    for opt in opts[:4]:
        lbl = opt.get("label", "")
        bw = max(90, int(d.textlength(lbl, font=f_btn)) + 36)
        if ox + bw > w - pad:
            break
        d.rounded_rectangle((ox, oy, ox + bw, oy + btn_h + 6), radius=8, fill=C_PANEL, outline=C_ACCENT, width=1)
        d.text((ox + bw // 2, oy + (btn_h + 6) // 2), lbl, fill=C_INK, font=f_btn, anchor="mm")
        ox += bw + 12

    img.putalpha(rounded_mask((w, h), radius))
    return img


def main() -> None:
    data = json.loads(FIXTURE.read_text())
    agents = data.get("agents", [])
    waiting = next((a for a in agents if a.get("status") == "waiting"), agents[0])

    DEST.mkdir(parents=True, exist_ok=True)
    render_grid(agents, 1280, 800, 64, 12, short=False, radius=24).save(DEST / "p4-guition-home.png")
    render_card(waiting, 1280, 800, radius=24).save(DEST / "p4-guition-card.png")
    render_grid(agents, 720, 720, 52, 8, short=True, radius=18).save(DEST / "p4-ws86-home.png")
    render_card(waiting, 720, 720, radius=18).save(DEST / "p4-ws86-card.png")
    print("Generated 4 ESP32-P4 overview images in", DEST)


if __name__ == "__main__":
    main()
