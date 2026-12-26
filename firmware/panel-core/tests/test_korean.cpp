#include <assert.h>
#include <algorithm>
#include <string>
#include <vector>
#include "deck_ui.h"
#include "font_big.h"
#include "font_round.h"
#include "font_square.h"

static constexpr int W = 240, H = 120, PAD = 240;
static constexpr uint16_t BG = 0x0841, FG = 0xef5d, GUARD = 0xdead;
struct Picture {
  std::vector<uint16_t> memory;
  Canvas c;
  Picture() : memory(W * H + 2 * PAD, GUARD), c{memory.data() + PAD, W, H} { c.fill(BG); }
  void guards() const {
    assert(std::all_of(memory.begin(), memory.begin() + PAD, [](uint16_t p) { return p == GUARD; }));
    assert(std::all_of(memory.end() - PAD, memory.end(), [](uint16_t p) { return p == GUARD; }));
  }
};

int main() {
  // The width/normalization tests also run on hosts without the optional pack.
  static const uint16_t codes[] = {0x3131, 0xAC00, 0xAC01, 0xD7A3};
  std::vector<uint8_t> pixels(4 * 6 * FONT_S.cellH, 0xff);
  const Font fallback{12, FONT_S.cellH, 4, codes, pixels.data()};
  Font primary = FONT_S;
#ifndef PANEL_KOREAN
  primary.fallback = &fallback;
#else
  (void)fallback;
#endif
  const Font& f = primary;
  {
    char text[8];
    copyUtf8(text, sizeof text, u8"A가");
    appendUtf8(text, sizeof text, u8"각B");
    assert(!strcmp(text, u8"A가각"));
    copyUtf8(text, 3, u8"가각");
    assert(!*text);
  }
  const int kw = glyphWidth(f, 0xAC00), aw = f.cellW;
  assert(kw > aw && textW(f, u8"A가B각") == 2 * aw + 2 * kw);
  assert(&glyphFont(f, 0xAC00) != &f);
  assert(glyphWidth(f, 0x1F680) == aw);  // unsupported emoji still uses '?'
  {
    const char* p = u8"각!";
    assert(textNext(p) == 0xAC01 && textNext(p) == '!' && !*p);
    p = u8"각";
    assert(textNext(p) == 0xAC01 && !*p);
    p = u8"ᄀ!";
    assert(textNext(p) == 0x1100 && textNext(p) == '!' && !*p);
  }
  const char* nfc = u8"A가각B힣 ㄱ";
  const char* nfd = u8"A가각B힣 ㄱ";
  assert(textW(f, nfc) == textW(f, nfd));
  for (bool tail : {false, true}) {
    for (int room = 0; room <= 150; ++room) {
      Picture a, b;
      const TextFit fit = fitText(f, nfc, room, tail);
      assert(fit.width <= room);
      const int wa = a.c.text(f, 0, 0, nfc, FG, room, tail);
      const int wb = b.c.text(f, 0, 0, nfd, FG, room, tail);
      assert(wa == fit.width && wb == wa && a.memory == b.memory);
      for (int y = 0; y < H; ++y)
        for (int x = room; x < W; ++x) assert(a.c.px[y * W + x] == BG);
      a.guards(); b.guards();
    }
  }
  {
    Picture a, b;
    textCentered(a.c, f, W / 2, 0, nfc, FG, 5 * aw + kw);
    const int width = fitText(f, nfc, 5 * aw + kw).width;
    b.c.text(f, W / 2 - width / 2, 0, nfc, FG, 5 * aw + kw);
    assert(a.memory == b.memory);
    a.guards();
  }
  {
    Picture a, b;
    const int rows = textWrapped(a.c, f, 0, 0, nfc, FG, 2 * kw, 3);
    assert(rows == textWrapped(b.c, f, 0, 0, nfd, FG, 2 * kw, 3));
    assert(a.memory == b.memory && rows == 3);
    a.guards(); b.guards();
    assert(textWrapped(a.c, f, 0, 0, u8"가\n각", FG, W, 3) == 2);
    assert(textWrapped(a.c, f, 0, 0, u8"가각힣", FG, 1, 3) == 3);
    std::string longText;
    for (int i = 0; i < 200; ++i) longText += u8"각";
    textWrapped(a.c, f, -15, -8, longText.c_str(), FG, 720, 5);
    a.guards();
  }
  // A complete compressed glyph matches its plain 4-bpp equivalent, also when
  // clipped to strips, drawn partly off screen, or stored byte-swapped.
  {
    static const uint8_t runs[] = {0, 255, 255, 255, 47};  // 204 opaque pixels
    static const uint32_t offsets[] = {0, 5};
    static const uint16_t cp[] = {0xAC00};
    const Font packed{12, 17, 1, cp, runs, nullptr, offsets};
    const Font raw{12, 17, 1, cp, pixels.data()};
    for (bool swapped : {false, true}) {
      Picture a, b;
      a.c.be = b.c.be = swapped;
      a.c.top = b.c.top = 3;
      a.c.glyph(packed, -3, -2, 0xAC00, FG);
      b.c.glyph(raw, -3, -2, 0xAC00, FG);
      assert(a.memory == b.memory);
      a.guards(); b.guards();
    }
  }
  {
    static const uint16_t cp[] = {0xAC00};
    static const uint8_t plain[] = {0x05, 0xaf, 0xfa, 0x50};
    static const uint8_t pixelRuns[] = {0, 0, 1, 2, 7, 2, 1, 0};
    static const uint8_t packed[] = {1, 0x1b, 0xe4};
    static const uint8_t byteRuns[] = {2, 1, 0x1b, 0xe4};
    const Font raw{4, 2, 1, cp, plain};
    for (const auto& stream : {std::vector<uint8_t>(pixelRuns, pixelRuns + sizeof pixelRuns),
                              std::vector<uint8_t>(packed, packed + sizeof packed),
                              std::vector<uint8_t>(byteRuns, byteRuns + sizeof byteRuns)}) {
      const uint32_t offsets[] = {0, uint32_t(stream.size())};
      const Font encoded{4, 2, 1, cp, stream.data(), nullptr, offsets};
      for (bool swapped : {false, true}) {
        Picture a, b;
        a.c.be = b.c.be = swapped;
        a.c.glyph(encoded, 4, 4, 0xAC00, FG);
        b.c.glyph(raw, 4, 4, 0xAC00, FG);
        assert(a.memory == b.memory);
      }
    }
  }
#ifdef PANEL_KOREAN
  // Check every generated stream and all 11,172 modern syllables at every
  // size. A blank or incomplete Hangul glyph is a generation failure.
  for (const Font* latin : {&FONT_XS, &FONT_S, &FONT_L, &FONT_XL, &FONT_XXL,
                            &FONT_B15, &FONT_B20, &FONT_M13, &FONT_Q16, &FONT_Q22,
                            &FONT_Q24B, &FONT_Q28B, &FONT_R30, &FONT_R30B, &FONT_R35}) {
    const Font& ko = *latin->fallback;
    assert(ko.cellH == latin->cellH && ko.offsets[0] == 0);
    for (int gi = 0; gi < ko.count; ++gi) {
      assert(gi == 0 || ko.codes[gi] > ko.codes[gi - 1]);
      unsigned area = 0;
      bool ink = false;
      uint32_t i = ko.offsets[gi], end = ko.offsets[gi + 1];
      assert(i < end);
      const unsigned format = ko.bits[i++];
      assert(format <= 2);
      if (format == 0) {
        for (; i < end; ++i) {
          area += (ko.bits[i] >> 2) + 1;
          ink = ink || (ko.bits[i] & 3);
        }
        assert(area == unsigned(ko.cellW) * ko.cellH);
      } else {
        while (i < end) {
          if (format == 1) {
            ink = bool(ko.bits[i++]) || ink;
            area += 4;
          } else {
            const unsigned tag = ko.bits[i++], count = (tag & 127) + 1;
            if (tag & 128) {
              assert(i < end);
              ink = bool(ko.bits[i++]) || ink;
            } else {
              assert(i + count <= end);
              for (unsigned n = 0; n < count; ++n) ink = bool(ko.bits[i++]) || ink;
            }
            area += count * 4;
          }
        }
        assert(area >= unsigned(ko.cellW) * ko.cellH && area < unsigned(ko.cellW) * ko.cellH + 4);
      }
      if (ko.codes[gi] >= 0xAC00 && ko.codes[gi] <= 0xD7A3) assert(ink);
    }
    for (uint32_t cp = 0xAC00; cp <= 0xD7A3; ++cp) assert(fontGlyphIndex(ko, cp) >= 0);
    for (uint32_t cp : {0x3131u, 0x314Bu, 0x3160u}) assert(fontGlyphIndex(ko, cp) >= 0);
  }
#endif
  puts("Korean: fallback widths, clipping, wrapping, Hangul composition and bitmap streams pass");
}
