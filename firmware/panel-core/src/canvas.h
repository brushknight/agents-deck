#pragma once
// Drawing into a plain RGB565 framebuffer. Every primitive clips, so callers
// may draw partly or fully outside the canvas.
#include <stddef.h>
#include <stdint.h>
#include <stdlib.h>

#include "font_data.h"

constexpr uint16_t rgb565(uint8_t r, uint8_t g, uint8_t b) {
  return (uint16_t)(((r & 0xF8) << 8) | ((g & 0xFC) << 3) | (b >> 3));
}

// Mix `fg` over `bg` with a 4-bit alpha (0 = bg, 15 = fg).
static inline uint16_t blend565(uint16_t bg, uint16_t fg, uint8_t a) {
  if (a >= 15) return fg;
  if (a == 0) return bg;
  const uint32_t na = 15 - a;
  const uint32_t r = (((bg >> 11) & 31) * na + ((fg >> 11) & 31) * a + 7) / 15;
  const uint32_t g = (((bg >> 5) & 63) * na + ((fg >> 5) & 63) * a + 7) / 15;
  const uint32_t b = ((bg & 31) * na + (fg & 31) * a + 7) / 15;
  return (uint16_t)(r << 11 | g << 5 | b);
}

// Decodes one code point and advances `p`. A malformed byte yields U+FFFD.
static inline uint32_t utf8Next(const char*& p) {
  const unsigned char c = (unsigned char)*p++;
  if (c < 0x80) return c;
  int extra = (c & 0xE0) == 0xC0 ? 1 : (c & 0xF0) == 0xE0 ? 2 : (c & 0xF8) == 0xF0 ? 3 : -1;
  if (extra < 0) return 0xFFFD;
  uint32_t cp = c & (0x3F >> extra);
  for (int i = 0; i < extra; i++) {
    const unsigned char n = (unsigned char)*p;
    if ((n & 0xC0) != 0x80) return 0xFFFD;
    cp = cp << 6 | (n & 0x3F);
    p++;
  }
  return cp;
}

static inline int utf8Len(const char* s) {
  int n = 0;
  while (*s) { utf8Next(s); n++; }
  return n;
}

// Read one display character, composing modern Hangul L+V(+T) and LV+T.
// This handles decomposed Korean from file names without changing stored text,
// paths or identifiers. It is deliberately not a general Unicode normalizer.
static inline uint32_t textNext(const char*& p) {
  uint32_t cp = utf8Next(p);
  if (cp >= 0x1100 && cp <= 0x1112) {
    const char* q = p;
    if (!*q) return cp;
    const uint32_t v = utf8Next(q);
    if (v < 0x1161 || v > 0x1175) return cp;
    cp = 0xAC00 + ((cp - 0x1100) * 21 + v - 0x1161) * 28;
    p = q;
  }
  if (cp >= 0xAC00 && cp <= 0xD7A3 && (cp - 0xAC00) % 28 == 0 && *p) {
    const char* q = p;
    const uint32_t t = utf8Next(q);
    if (t >= 0x11A8 && t <= 0x11C2) { cp += t - 0x11A7; p = q; }
  }
  return cp;
}

static inline int fontGlyphIndex(const Font& f, uint32_t cp) {
  int lo = 0, hi = f.count - 1;
  while (lo <= hi) {
    const int mid = (lo + hi) / 2;
    if (f.codes[mid] == cp) return mid;
    if (f.codes[mid] < cp) lo = mid + 1; else hi = mid - 1;
  }
  return -1;
}

static inline const Font& glyphFont(const Font& f, uint32_t cp) {
  if (!f.fallback) return f;
  for (const Font* g = &f; g; g = g->fallback)
    if (fontGlyphIndex(*g, cp) >= 0) return *g;
  return f;  // unsupported characters use this font's '?'
}

static inline int glyphWidth(const Font& f, uint32_t cp) { return f.fallback ? glyphFont(f, cp).cellW : f.cellW; }

static inline int fontTextWidth(const Font& f, const char* s) {
  int w = 0;
  while (*s) w += glyphWidth(f, textNext(s));
  return w;
}

struct TextFit {
  const char* begin;
  const char* end;
  int width;
  bool cut;
};

// The same fit is used to centre and draw, including a full-width fallback and
// an ellipsis. Keep a suffix for paths, without splitting a composed syllable.
static inline TextFit fitText(const Font& f, const char* s, int maxW = -1, bool keepTail = false) {
  const char* end = s;
  int w = 0;
  while (*end) w += glyphWidth(f, textNext(end));
  if (maxW < 0 || w <= maxW) return {s, end, w, false};
  const int ell = glyphWidth(f, 0x2026);
  if (maxW < ell) return {s, s, 0, false};
  const int room = maxW - ell;
  if (keepTail) {
    const char* start = s;
    while (*start && w > room) w -= glyphWidth(f, textNext(start));
    return {start, end, w + ell, true};
  }
  const char* p = s;
  w = 0;
  while (*p) {
    const char* q = p;
    const int advance = glyphWidth(f, textNext(q));
    if (w + advance > room) break;
    w += advance;
    p = q;
  }
  return {s, p, w + ell, true};
}

struct Canvas {
  uint16_t* px;
  int w, h;
  // The first row there is (rows top..h-1). A strip of a taller picture:
  // px points where row 0 would be, and only rows top..h-1 are memory.
  int top = 0;
  // Pixels kept byte-swapped (high byte first), as a QSPI panel takes them, so
  // the frame goes out with a plain copy (qspi_fast.h). The colours given to
  // these functions are always plain RGB565; enc() and dec() convert at the
  // edge (a solid fill converts its colour once).
  bool be = false;
  uint16_t enc(uint16_t c) const { return be ? (uint16_t)(c << 8 | c >> 8) : c; }
  uint16_t dec(uint16_t c) const { return enc(c); }

  // n pixels of one (already encoded) colour from p: two to a 32-bit store,
  // four stores a turn (a board's frame is in PSRAM, where every store counts).
  static void run(uint16_t* p, int n, uint16_t v) {
    if (n <= 0) return;
    if ((uintptr_t)p & 2) { *p++ = v; n--; }
    uint32_t* q = (uint32_t*)p;
    const uint32_t vv = (uint32_t)v << 16 | v;
    int pairs = n >> 1;
    for (; pairs >= 4; pairs -= 4, q += 4) { q[0] = vv; q[1] = vv; q[2] = vv; q[3] = vv; }
    while (pairs-- > 0) *q++ = vv;
    if (n & 1) *(uint16_t*)q = v;
  }

  void fill(uint16_t c) { run(px + (size_t)top * w, w * (h - top), enc(c)); }

  // Every pixel at half its brightness (a 50% black layer), two at a time.
  void dim50() {
    uint32_t* q = (uint32_t*)(px + (size_t)top * w);
    const size_t pairs = (size_t)w * (h - top) / 2;
    for (size_t i = 0; i < pairs; i++) {
      uint32_t v = q[i];
      if (be) v = ((v & 0x00FF00FFu) << 8) | ((v >> 8) & 0x00FF00FFu);
      v = (v >> 1) & 0x7BEF7BEFu;            // each channel halved
      if (be) v = ((v & 0x00FF00FFu) << 8) | ((v >> 8) & 0x00FF00FFu);
      q[i] = v;
    }
  }

  void rect(int x, int y, int rw, int rh, uint16_t c) {
    c = enc(c);
    int x1 = x + rw, y1 = y + rh;
    if (x < 0) x = 0;
    if (y < top) y = top;
    if (x1 > w) x1 = w;
    if (y1 > h) y1 = h;
    for (int yy = y; yy < y1; yy++) run(px + (size_t)yy * w + x, x1 - x, c);
  }

  // Outline of thickness t, drawn inside the given box.
  void frame(int x, int y, int fw, int fh, uint16_t c, int t = 1) {
    rect(x, y, fw, t, c);
    rect(x, y + fh - t, fw, t, c);
    rect(x, y + t, t, fh - 2 * t, c);
    rect(x + fw - t, y + t, t, fh - 2 * t, c);
  }

  // Bresenham line with a t-by-t square brush whose top-left corner follows the line.
  void line(int x0, int y0, int x1, int y1, uint16_t c, int t = 1) {
    const int dx = abs(x1 - x0), sx = x0 < x1 ? 1 : -1;
    const int dy = -abs(y1 - y0), sy = y0 < y1 ? 1 : -1;
    int err = dx + dy;
    for (int guard = 0; guard < 4096; guard++) {
      rect(x0, y0, t, t, c);
      if (x0 == x1 && y0 == y1) break;
      const int e2 = 2 * err;
      if (e2 >= dy) { err += dy; x0 += sx; }
      if (e2 <= dx) { err += dx; y0 += sy; }
    }
  }

  static int glyphIndex(const Font& f, uint32_t cp) {
    return fontGlyphIndex(f, cp);
  }

  // One glyph with its cell's top-left corner at (x, y). Unknown code points draw '?'.
  void glyph(const Font& primary, int x, int y, uint32_t cp, uint16_t c) {
    const Font& f = glyphFont(primary, cp);
    int gi = glyphIndex(f, cp);
    if (gi < 0) gi = glyphIndex(f, '?');
    if (gi < 0) return;
    if (f.offsets) {
      unsigned pos = 0;
      const unsigned area = unsigned(f.cellW) * f.cellH;
      uint32_t i = f.offsets[gi];
      const uint32_t limit = f.offsets[gi + 1];
      const uint8_t format = f.bits[i++];
      auto paint = [&](uint8_t a) {
        if (a && pos < area) {
          const int xx = x + int(pos % f.cellW), yy = y + int(pos / f.cellW);
          if (xx >= 0 && xx < w && yy >= top && yy < h)
            px[yy * w + xx] = a == 15 ? enc(c) : enc(blend565(dec(px[yy * w + xx]), c, a));
        }
        ++pos;
      };
      auto packed = [&](uint8_t b) {
        for (int shift = 6; shift >= 0 && pos < area; shift -= 2) paint(((b >> shift) & 3) * 5);
      };
      if (format == 1) {
        while (i < limit && pos < area) packed(f.bits[i++]);
        return;
      }
      if (format == 2) {
        while (i < limit && pos < area) {
          const uint8_t b = f.bits[i++];
          const unsigned count = (b & 127) + 1;
          if (b & 128) {
            if (i >= limit) break;
            const uint8_t value = f.bits[i++];
            for (unsigned n = 0; n < count && pos < area; ++n) packed(value);
          } else {
            for (unsigned n = 0; n < count && i < limit && pos < area; ++n) packed(f.bits[i++]);
          }
        }
        return;
      }
      if (format != 0) return;
      for (; i < limit && pos < area; ++i) {
        const uint8_t b = f.bits[i], a = (b & 3) * 5;
        const unsigned end = pos + (b >> 2) + 1;
        if (!a) { pos = end; continue; }
        while (pos < end && pos < area) paint(a);
      }
      return;
    }
    const int stride = (f.cellW + 1) / 2;
    const uint8_t* g = f.bits + (size_t)gi * stride * f.cellH;
    for (int gy = 0; gy < f.cellH; gy++) {
      const int yy = y + gy;
      if (yy < top || yy >= h) continue;
      for (int gx = 0; gx < f.cellW; gx++) {
        const int xx = x + gx;
        if (xx < 0 || xx >= w) continue;
        const uint8_t b = g[gy * stride + gx / 2];
        const uint8_t a = (gx & 1) ? (b & 0x0F) : (b >> 4);
        if (a) px[yy * w + xx] = a >= 15 ? enc(c) : enc(blend565(dec(px[yy * w + xx]), c, a));
      }
    }
  }

  // UTF-8 text, top-left at (x, y). With maxW >= 0 the text is cut to fit and
  // ends with "…". `keepTail` cuts the start instead (useful for paths).
  // Returns the width drawn in pixels.
  int text(const Font& f, int x, int y, const char* s, uint16_t c, int maxW = -1, bool keepTail = false) {
    const TextFit fit = fitText(f, s, maxW, keepTail);
    if (y >= h || y + f.cellH <= top) return fit.width;  // not in these rows (a strip)
    int cx = x;
    if (fit.cut && keepTail) { glyph(f, cx, y, 0x2026, c); cx += glyphWidth(f, 0x2026); }
    s = fit.begin;
    while (s < fit.end) {
      const uint32_t cp = textNext(s);
      glyph(f, cx, y, cp, c);
      cx += glyphWidth(f, cp);
    }
    if (fit.cut && !keepTail) { glyph(f, cx, y, 0x2026, c); cx += glyphWidth(f, 0x2026); }
    return cx - x;
  }
};
