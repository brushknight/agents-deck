#!/usr/bin/env python3
"""Build replaceable Korean fallback bitmaps, not a runtime TTF dependency.

Install tools/requirements-fonts.txt, then run this script. The default source
is a pinned, hash-checked Noto Sans KR. To compare another OFL family, pass
--font file.ttf --family Name --license license-file --output out/font.cpp.
Keep that family's copyright and license alongside any distributed bitmaps.
"""
import argparse
import hashlib
import json
import math
from pathlib import Path
import re
import unicodedata
import urllib.request

from fontTools.ttLib import TTFont
from PIL import Image, ImageDraw, ImageFont

import make_font
import make_font_big
import make_font_round
import make_font_square

ROOT = make_font.ROOT
SOURCE = ("https://raw.githubusercontent.com/google/fonts/"
          "4efc2774c63917927efe769ca845def6bd6debae/ofl/notosanskr/NotoSansKR%5Bwght%5D.ttf")
SHA256 = "194018e6b2b293a7964f037b25c0249ce1418bc9ab3c971060a03aa57861e252"
# Modern syllables, conjoining/compatibility Jamo, Korean punctuation.
# Hanja and historic syllable shaping are outside this pack's scope.
CODES = sorted(set(range(0xAC00, 0xD7A4)) | set(range(0x1100, 0x1200)) |
               set(range(0x3131, 0x318F)) | set(range(0x3000, 0x3040)))
MODERN_JAMO = set(range(0x1100, 0x1113)) | set(range(0x1161, 0x1176)) | set(range(0x11A8, 0x11C3))
REQUIRED = set(range(0xAC00, 0xD7A4)) | set(range(0x3131, 0x3164)) | MODERN_JAMO
SIZES = make_font.FONTS + make_font_big.FONTS + make_font_square.FONTS + make_font_round.FONTS


def glyph_sources(cmap):
    # Some UI families omit encoded conjoining Jamo. Standalone modern letters
    # can use the corresponding compatibility form; syllables compose in textNext.
    names = {unicodedata.name(chr(cp), ""): cp for cp in range(0x3131, 0x318F) if cp in cmap}
    sources = {}
    for cp in CODES:
        if cp in cmap:
            sources[cp] = cp
        elif cp in MODERN_JAMO:
            name = unicodedata.name(chr(cp)).split(" ", 2)[2]
            if "HANGUL LETTER " + name in names:
                sources[cp] = names["HANGUL LETTER " + name]
    missing = sorted(REQUIRED - sources.keys())
    if missing:
        raise ValueError(f"source lacks {len(missing)} required characters; first U+{missing[0]:04X}")
    return sources


def rle2(values):
    """Quantize to four alpha levels; each byte holds 1..64 equal pixels."""
    out = bytearray()
    prev, count = -1, 0
    for value in values:
        alpha = min(3, (value + 42) // 85)
        if alpha == prev and count < 64:
            count += 1
        else:
            if count:
                out.append(((count - 1) << 2) | prev)
            prev, count = alpha, 1
    if count:
        out.append(((count - 1) << 2) | prev)
    return out


def packbits(values):
    """Byte-wise PackBits: high bit repeats one byte, otherwise literal bytes."""
    out, i = bytearray(), 0
    while i < len(values):
        run = 1
        while i + run < len(values) and run < 128 and values[i + run] == values[i]:
            run += 1
        if run >= 3:
            out.extend((0x80 | (run - 1), values[i]))
            i += run
        else:
            start = i
            i += run
            while i < len(values) and i - start < 128:
                if i + 2 < len(values) and values[i] == values[i + 1] == values[i + 2]:
                    break
                i += 1
            out.append(i - start - 1)
            out.extend(values[start:i])
    return out


def encode(values):
    values = list(values)
    packed = bytearray((len(values) + 3) // 4)
    for i, value in enumerate(values):
        packed[i // 4] |= min(3, (value + 42) // 85) << (6 - 2 * (i % 4))
    # Prefix selects pixel runs, plain packed pixels, or packed byte runs.
    candidates = [bytes([0]) + rle2(values), bytes([1]) + packed, bytes([2]) + packbits(packed)]
    return min(candidates, key=len)


def source_font(args):
    if args.font:
        return args.font
    cached = ROOT / "out/fonts/NotoSansKR.ttf"
    cached.parent.mkdir(parents=True, exist_ok=True)
    if not cached.exists() or hashlib.sha256(cached.read_bytes()).hexdigest() != SHA256:
        with urllib.request.urlopen(SOURCE, timeout=60) as response:
            data = response.read()
        if hashlib.sha256(data).hexdigest() != SHA256:
            raise ValueError("Noto Sans KR source hash mismatch")
        cached.write_bytes(data)
    return cached


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--font", type=Path)
    ap.add_argument("--family", default="Noto Sans KR")
    ap.add_argument("--license", type=Path, default=ROOT / "tools/OFL-notosanskr.txt")
    ap.add_argument("--output", type=Path, default=ROOT / "src/font_korean.cpp")
    args = ap.parse_args()
    if args.font:
        # A local copy of Noto is fine; another family needs its own notice.
        if (hashlib.sha256(args.font.read_bytes()).hexdigest() != SHA256 and
                (args.family == "Noto Sans KR" or args.license == ROOT / "tools/OFL-notosanskr.txt")):
            ap.error("an alternate source needs --family and --license")
    license_text = "\n".join(line.rstrip() for line in args.license.read_text(encoding="utf-8").splitlines()) + "\n"
    path = source_font(args)
    source_hash = hashlib.sha256(path.read_bytes()).hexdigest()
    with TTFont(path) as tt:
        cmap = tt.getBestCmap()
        sources = glyph_sources(cmap)
        codes = sorted(sources)
        variable = "fvar" in tt
    # Read the checked-in cell heights; Latin fonts remain byte-for-byte intact.
    heights = {}
    for name in ("font_data.h", "font_big.h", "font_square.h", "font_round.h"):
        heights.update({n: int(h) for n, h in re.findall(
            r"static const Font FONT_(\w+) = \{\d+, (\d+),", (ROOT / "src" / name).read_text())})
    out = ["// Generated by tools/make_font_korean.py. Do not edit.",
           f"// Family: {args.family}; source SHA-256: {source_hash}",
           f"// Copyright and license: {args.license.name}",
           '#include "font.h"', "#ifdef PANEL_KOREAN", "",
           'static const char kKoreanLicense[] = R"OFL(' + license_text + ')OFL";', "",
           "static const uint16_t kKoreanCodes[] = {", make_font.c_array(codes, 12, "0x%04X"), "};"]
    manifest = {"family": args.family, "source_sha256": source_hash,
                "license": args.license.name, "glyph_count": len(codes), "format": "adaptive-2bpp-v1",
                "standalone_jamo_substitutions": sum(cp != src for cp, src in sources.items()), "fonts": []}
    for name, latin_width, weight in SIZES:
        em = latin_width / 0.6
        font = ImageFont.truetype(str(path), em)
        if variable:
            font.set_variation_by_axes([weight])
        # Static alternatives should be provided per weight if comparing weight.
        width, height = math.ceil(em), heights[name]
        baseline = make_font.load(latin_width, weight).getmetrics()[0]
        bits, offsets = bytearray(), [0]
        for cp in codes:
            image = Image.new("L", (width, height))
            draw = ImageDraw.Draw(image)
            advance = font.getlength(chr(sources[cp]))
            draw.text(((width - advance) / 2, baseline), chr(sources[cp]), font=font, fill=255, anchor="ls")
            bits.extend(encode(image.getdata()))
            offsets.append(len(bits))
        out += [f"static const uint32_t kKO{name}Offsets[] = {{",
                make_font.c_array(offsets, 12, "%d"), "};",
                f"static const uint8_t kKO{name}Bits[] = {{",
                make_font.c_array(bits, 32, "%d"), "};",
                f"const Font FONT_KO_{name} = {{{width}, {height}, {len(codes)}, kKoreanCodes, kKO{name}Bits, nullptr, kKO{name}Offsets, kKoreanLicense}};", ""]
        size = len(bits) + 4 * len(offsets)
        manifest["fonts"].append({"name": name, "width": width, "height": height, "weight": weight,
                                  "bitmap_bytes": len(bits), "offset_bytes": 4 * len(offsets)})
        print(f"{name}: {width}x{height}, {weight}, {size:,} bytes", flush=True)
    out.append("#endif  // PANEL_KOREAN\n")
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_text("\n".join(out), encoding="utf-8", newline="\n")
    args.output.with_suffix(".json").write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")


if __name__ == "__main__":
    main()
