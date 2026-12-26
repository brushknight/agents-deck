#pragma once
// The deck's look, shared by the touch layouts: the palette, how a status
// paints a tile (AgentLook in clients/flutter/agents_ui), the tile's status
// line (agentMetaLine), and text helpers for the bitmap fonts.
#include <ctype.h>
#include <stdio.h>
#include <string.h>

#include "canvas.h"
#include "model.h"
#include "view.h"

// ---------------------------------------------------------------- theme

struct Theme {
  uint16_t bg, panel, ink, dim, accent, line;
  uint16_t emptyFill, emptyOutline, ringTrack, ringTrackOnAccent, focusedFill, focusedAccent;
};

// The deck's palette (clients/flutter/agents_ui/lib/src/tokens/deck_tokens.dart
// and tokens/deck_hud.dart). An AMOLED wants a true-black background.
static inline Theme deckTheme(bool trueBlack) {
  Theme t;
  t.bg = trueBlack ? rgb565(0, 0, 0) : rgb565(0x0A, 0x0A, 0x0A);
  t.panel = rgb565(0x14, 0x14, 0x12);
  t.ink = rgb565(0xE8, 0xE4, 0xDC);
  t.dim = rgb565(0x7A, 0x77, 0x6F);
  t.accent = rgb565(0xFF, 0x4D, 0x00);
  t.line = rgb565(0x26, 0x26, 0x22);
  t.emptyFill = trueBlack ? rgb565(0x06, 0x06, 0x06) : rgb565(0x0B, 0x0B, 0x0B);
  t.emptyOutline = rgb565(0x26, 0x26, 0x22);
  t.ringTrack = rgb565(0x2A, 0x29, 0x25);
  t.ringTrackOnAccent = blend565(t.accent, t.bg, 4);   // 0x400A0A0A over the accent
  t.focusedFill = rgb565(0x24, 0x24, 0x1F);
  t.focusedAccent = rgb565(0xFF, 0x6A, 0x26);
  return t;
}

static inline uint16_t toolColor(const Theme& t, ToolKind k) {
  switch (k) {
    case ToolKind::Claude: return rgb565(0xC9, 0x8B, 0x6B);
    case ToolKind::Codex:  return rgb565(0x4F, 0xB3, 0xA6);
    case ToolKind::Gemini: return rgb565(0x6F, 0x8F, 0xD8);
    default:               return t.dim;
  }
}

// ---------------------------------------------------------------- machines

// A machine's colour by the number the service gives it (Agent.machine_color;
// docs/protocol.md, Machines): the same palette as every other screen
// (deck_machine_rgb in the kit, art/machine_colors.dart, art/colors.js).
static inline uint16_t machineRgb(uint8_t n) {
  static const uint8_t rgb[8][3] = {
      {0x4F, 0xB3, 0xA6}, {0xE8, 0xB9, 0x4A}, {0x8F, 0xA8, 0xE8}, {0xD9, 0x7B, 0xA6},
      {0x9B, 0xC4, 0x6B}, {0xC9, 0x8B, 0x6B}, {0xB4, 0x8F, 0xE0}, {0xE0, 0x7A, 0x5F},
  };
  const uint8_t* c = rgb[n < 8 ? n : 0];
  return rgb565(c[0], c[1], c[2]);
}

// A machine out of reach: its letter on the rule colour in muted ink; its
// tiles' dashed edge.
constexpr uint16_t kMachineOffFill = rgb565(0x3B, 0x3A, 0x36);
constexpr uint16_t kMachineOffInk = rgb565(0x9A, 0x96, 0x8C);
constexpr uint16_t kMachineGoneEdge = rgb565(0x55, 0x52, 0x4B);

// What every screen says for a machine that can't be reached: the service's
// word (node.AwayWord; testdata/ui/machines.json, checked by tests/test_words.cpp).
#define DECK_AWAY_WORD "out of reach"

// A machine's letter: `side` px square in its colour (grey when off), the
// letter in ink centred on it.
static inline void machineLetter(Canvas& c, const Font& f, int x, int y, int side, char letter, uint8_t color,
                                 bool off) {
  c.rect(x, y, side, side, off ? kMachineOffFill : machineRgb(color));
  const char s[2] = {letter ? letter : '?', 0};
  // The glyph's cap height is about half the cell, from a third of the way down.
  c.text(f, x + (side - f.cellW) / 2 + (f.cellW > 7 ? 1 : 0), y + side / 2 - f.cellH / 2, s,
         off ? kMachineOffInk : rgb565(0x0A, 0x0A, 0x0A), side);
}

// How a status paints its tile (AgentLook.of in rules/agent_look.dart).
struct Look {
  uint16_t fill, body, label, meta, chip, ring, ringTrack;
  bool stripes;
  bool gone;   // its machine is out of reach: grey, a dashed edge, no ring
};

static inline bool hungry(const Agent& a) { return a.status == Status::Idle && a.unseen; }

static inline Look lookOf(const Theme& t, const Agent& a) {
  const uint16_t chip = toolColor(t, a.tool);
  if (a.gone) return Look{t.panel, kMachineGoneEdge, t.dim, t.dim, kMachineOffFill, t.panel, t.panel, false, true};
  Look l{t.panel, t.dim, t.dim, t.dim, chip, t.accent, t.ringTrack, false, false};
  switch (a.status) {
    case Status::Waiting:
      l = Look{t.accent, t.bg, t.bg, t.bg, t.bg, t.bg, t.ringTrackOnAccent, false, false};
      break;
    case Status::Error:    l = Look{t.panel, t.ink, t.ink, t.accent, chip, t.accent, t.ringTrack, false, false}; break;
    case Status::Running:  l = Look{t.panel, t.accent, t.ink, t.dim, chip, t.accent, t.ringTrack, false, false}; break;
    case Status::Starting: l = Look{t.panel, t.dim, t.ink, t.dim, chip, t.accent, t.ringTrack, false, false}; break;
    case Status::Idle:
      if (a.unseen) l = Look{t.panel, t.accent, t.ink, t.accent, chip, t.accent, t.ringTrack, true, false};
      break;
    default: break;
  }
  if (a.focused) l.fill = l.fill == t.accent ? t.focusedAccent : t.focusedFill;   // its terminal is in front
  return l;
}

// ---------------------------------------------------------------- text

// A tool's short verb, lower case: "edit", "web", "agent"; "thinking" with
// no tool (toolVerb in rules/status_words.dart, verb in rules/words.js).
// buf holds the lower-cased tool when no other word stands for it.
static inline const char* toolVerb(const char* tool, char* buf, size_t cap) {
  size_t i = 0;
  for (; tool[i] && i < cap - 1; i++) buf[i] = (char)tolower((unsigned char)tool[i]);
  buf[i] = '\0';
  if (!buf[0]) return "thinking";
  if (!strcmp(buf, "todowrite")) return "plan";
  if (!strcmp(buf, "multiedit") || !strcmp(buf, "notebookedit")) return "edit";
  if (!strcmp(buf, "webfetch")) return "web";
  if (!strcmp(buf, "websearch")) return "search";
  if (!strcmp(buf, "task")) return "agent";
  if (!strcmp(buf, "compact")) return "compacting";
  return buf;
}

// Claude's turn is over and only its subagents work: the service says so in
// the activity line ("3 subagents working"; subsOnly in rules/words.js).
static inline bool subagentsOnly(const Agent& a) {
  if (!a.subagents) return false;
  const char* p = a.actDetail;
  if (!isdigit((unsigned char)*p)) return false;
  while (isdigit((unsigned char)*p)) p++;
  return !strcmp(p, " subagents working") || !strcmp(p, " subagent working");
}

// The tile's second line (agentMetaLine in rules/status_words.dart, tileMeta
// in rules/words.js; testdata/ui/words.json, checked by tests/test_words.cpp).
static inline void metaLine(const Agent& a, int64_t nowEpoch, char* out, size_t cap) {
  char age[8];
  fmtAge(a.statusSince ? nowEpoch - a.statusSince : 0, age, sizeof age);
  switch (a.status) {
    case Status::Running: {
      char verb[16];
      if (subagentsOnly(a)) {   // only its subagents work: "3 subagents"
        snprintf(out, cap, "%u subagent%s" DECK_DOT "%d%% ctx", (unsigned)a.subagents, a.subagents == 1 ? "" : "s",
                 ctxPct(a));
        return;
      }
      snprintf(out, cap, "%s" DECK_DOT "%d%% ctx", toolVerb(a.actTool, verb, sizeof verb), ctxPct(a));
      return;
    }
    case Status::Waiting:
      if (!a.waitKind[0]) { snprintf(out, cap, "needs you"); return; }
      if (!strcmp(a.waitKind, "permission")) {
        // "Run command · make": what comes before the first "·", lower case,
        // at most 31 bytes, cut where a character starts.
        char word[32];
        const char* p = a.promptCtx;
        while (*p == ' ') p++;
        const char* dot = strstr(p, "\xC2\xB7");
        size_t n = dot ? (size_t)(dot - p) : strlen(p);
        if (n > sizeof word - 1) {
          n = sizeof word - 1;
          while (n && ((unsigned char)p[n] & 0xC0) == 0x80) n--;
        }
        for (size_t i = 0; i < n; i++) word[i] = (char)tolower((unsigned char)p[i]);
        while (n && word[n - 1] == ' ') n--;
        word[n] = '\0';
        if (n) snprintf(out, cap, "allow %s?", word); else snprintf(out, cap, "allow?");
      } else if (!strcmp(a.waitKind, "question")) {
        if (a.optCount) snprintf(out, cap, "pick 1 of %u", (unsigned)a.optCount); else snprintf(out, cap, "question");
      } else {
        snprintf(out, cap, "needs input");
      }
      return;
    case Status::Idle:
      if (a.unseen) snprintf(out, cap, "hungry" DECK_DOT "feed me");
      else snprintf(out, cap, "done" DECK_DOT "%s ago", age);
      return;
    case Status::Unknown: snprintf(out, cap, "done" DECK_DOT "%s ago", age); return;
    case Status::Error:    snprintf(out, cap, "%s", a.errMsg[0] ? a.errMsg : "error"); return;
    case Status::Starting: snprintf(out, cap, "starting"); return;
    case Status::Exited:
      if (a.lost) snprintf(out, cap, "lost with tmux");
      else if (a.resumable) snprintf(out, cap, "ended" DECK_DOT "resumable");
      else snprintf(out, cap, "exited" DECK_DOT "%s ago", age);
      return;
  }
  out[0] = '\0';
}

// The tile's second line as a board draws it: the away word while its
// machine is out of reach (the rest of the tile keeps its last state), else
// metaLine.
static inline void tileLine(const Agent& a, int64_t nowEpoch, char* out, size_t cap) {
  if (a.gone) { snprintf(out, cap, DECK_AWAY_WORD); return; }
  metaLine(a, nowEpoch, out, cap);
}

// Turns the pixels of a rectangle into greys at about half their light, on
// `bg` (a pet on a tile whose machine is out of reach: it keeps its shape,
// not its colours). Only the rows this strip of the canvas holds.
static inline void greyOut(Canvas& c, int x, int y, int w, int h, uint16_t bg) {
  const int x0 = x < 0 ? 0 : x, x1 = x + w > c.w ? c.w : x + w;
  const int y0 = y < c.top ? c.top : y, y1 = y + h > c.h ? c.h : y + h;
  const uint16_t back = c.enc(bg);
  for (int row = y0; row < y1; row++)
    for (int col = x0; col < x1; col++) {
      uint16_t& p = c.px[(size_t)row * c.w + col];
      if (p == back) continue;
      const uint16_t v = c.dec(p);
      const int r = (v >> 11) * 255 / 31, g = ((v >> 5) & 63) * 255 / 63, b = (v & 31) * 255 / 31;
      const uint8_t l = (uint8_t)((r * 54 + g * 183 + b * 19) >> 8);
      p = c.enc(blend565(bg, rgb565(l, l, l), 7));
    }
}

// A 1 px dashed edge inside r (a tile whose machine is out of reach).
static inline void dashedFrame(Canvas& c, int x, int y, int w, int h, uint16_t col, int dash = 4, int gap = 3) {
  for (int t = 0; t < w; t += dash + gap) {
    const int n = t + dash > w ? w - t : dash;
    c.rect(x + t, y, n, 1, col);
    c.rect(x + t, y + h - 1, n, 1, col);
  }
  for (int t = 0; t < h; t += dash + gap) {
    const int n = t + dash > h ? h - t : dash;
    c.rect(x, y + t, 1, n, col);
    c.rect(x + w - 1, y + t, 1, n, col);
  }
}

static inline int textW(const Font& f, const char* s) { return utf8Len(s) * f.cellW; }

static inline void textCentered(Canvas& c, const Font& f, int cx, int y, const char* s, uint16_t col, int maxW) {
  const int w = textW(f, s);
  const int shown = w > maxW ? (maxW / f.cellW) * f.cellW : w;
  c.text(f, cx - shown / 2, y, s, col, maxW);
}

// Word-wrapped text in at most maxLines lines of maxW pixels; the last line
// ends in "…" when the text doesn't fit. Returns the lines used.
static inline int textWrapped(Canvas& c, const Font& f, int x, int y, const char* s, uint16_t col, int maxW,
                              int maxLines, int lineH = 0) {
  if (!lineH) lineH = f.cellH;
  const int per = maxW / f.cellW;
  if (per <= 0 || maxLines <= 0) return 0;
  int lines = 0;
  const char* p = s;
  char buf[256];
  while (*p && lines < maxLines) {
    while (*p == ' ') p++;
    if (!*p) break;
    // Take up to `per` code points; break at the last space if the text goes on.
    const char* q = p;
    const char* lastSpace = nullptr;
    int n = 0;
    while (*q && n < per) {
      if (*q == ' ') lastSpace = q;
      utf8Next(q);
      n++;
    }
    const char* end = q;
    if (*q && lastSpace && lastSpace > p && lines < maxLines - 1) end = lastSpace;
    if (lines == maxLines - 1 && *q) end = p + strlen(p);   // last line: let text() add the ellipsis
    size_t len = (size_t)(end - p);
    if (len >= sizeof buf) len = sizeof buf - 1;
    memcpy(buf, p, len);
    buf[len] = '\0';
    c.text(f, x, y + lines * lineH, buf, col, maxW);
    lines++;
    p = end;
  }
  return lines;
}

