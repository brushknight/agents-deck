#pragma once
#include <stdint.h>

// Fixed-cell bitmap. Plain glyphs are cellH rows of (cellW + 1) / 2 bytes,
// high alpha nibble first. With offsets, a glyph starts with a format byte:
// 0: pixel runs (high six bits = length - 1, low two bits = alpha).
// 1: four packed 2-bit alpha values per byte, high bits first.
// 2: packed pixels with byte runs (high bit repeats the following byte;
//    otherwise copy literal bytes; low seven bits = byte count - 1).
// Alpha levels are 0, 5, 10, 15. All pixels run left to right, top to bottom.
// Only the last packed byte may have padding. `codes` is sorted.
struct Font {
  uint8_t cellW, cellH;
  uint16_t count;
  const uint16_t* codes;
  const uint8_t* bits;
  const Font* fallback = nullptr;
  const uint32_t* offsets = nullptr;  // count + 1 entries, byte offsets into bits
  const char* license = nullptr;     // bundled font copyright and license text
};

#ifdef PANEL_KOREAN
#include "font_korean.h"
#define PANEL_FONT_FALLBACK(name) (&FONT_KO_##name)
#else
#define PANEL_FONT_FALLBACK(name) nullptr
#endif
