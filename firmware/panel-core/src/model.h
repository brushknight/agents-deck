#pragma once
// The fleet as the board keeps it: fixed-size, no heap, only the fields the
// screen uses. deck_model.h fills it from Deck Link (docs/link/protocol.md).
#include <stddef.h>
#include <stdint.h>
#include <string.h>

#include "deck_pet.h"
#include "timeutil.h"

// Agents kept in memory. The 1.47" board keeps 16; boards with PSRAM and a
// paged grid set more with -DPANEL_MAX_AGENTS=64.
#ifndef PANEL_MAX_AGENTS
#define PANEL_MAX_AGENTS 16
#endif
constexpr int kMaxAgents = PANEL_MAX_AGENTS;
constexpr int kMaxOptions = 6;   // link.options: Prompt.options max_count
// Answer labels kept per option; big screens show them whole (link.options allows 96).
// The card's "last prompt", or its last answer (link.options allows 160 each).
#ifndef PANEL_LAST_PROMPT
#define PANEL_LAST_PROMPT 96
#endif
#ifndef PANEL_OPTION_LABEL
#define PANEL_OPTION_LABEL 40
#endif

enum class Status : uint8_t { Starting, Running, Waiting, Idle, Error, Exited, Unknown };
enum class Species : uint8_t { Claude, Codex };   // Codex is drawn as the onigiri

// Pixel hats: one per working folder, chosen by the daemon. The order is the
// protocol's (docs/protocol.md) and sprites.h draws by the same index.
static const char* const kHatShapes[] = {"hard hat", "cap", "beanie", "helmet", "wizard", "beret", "chef",
                                         "crown", "headphones", "propeller", "top hat", "cowboy", "bandana"};
static const char* const kHatColors[] = {"teal", "blue", "yellow", "green", "purple", "pink", "sky", "ink"};
constexpr int kHatShapeCount = 13, kHatColorCount = 8;
constexpr uint8_t kHatInk = 7;

// What the board knows of the Deck Link connection, for the screen.
enum class LinkState : uint8_t {
  Connecting,   // Hello sent, no Welcome yet
  Unapproved,   // Welcome with approved = false: agentctl devices approve <name>
  Live,
  Lost,         // was live, nothing from the deck for 15 s ("deck offline")
};

// One answer of a waiting prompt.
struct Option {
  char key[8];
  char label[PANEL_OPTION_LABEL];
  bool primary;
  bool selected;  // ticked answer of a pick-any question; label starts "[x] "
};

// Working subagents kept per agent, for the card's list (Deck Link sends up
// to six; Agent.subagents counts them all).
#ifndef PANEL_SUBAGENTS
#define PANEL_SUBAGENTS 3
#endif
constexpr int kMaxSubs = PANEL_SUBAGENTS;

// One working subagent (CARD): its task, its type and its latest tool.
struct Subagent {
  char title[40];           // the task it was given: "map the payment retry paths"
  char type[16];            // "Explore", "general-purpose", "" when unknown
  char tool[16];            // its latest tool, for its critter's pose; "" when none yet
};

// Which harness runs the agent (Deck Link's Tool), for the tile's corner chip.
enum class ToolKind : uint8_t { Other, Claude, Codex, Gemini };

struct Agent {
  char id[12];              // Deck Link ids are at most 11 bytes (link.options)
  uint8_t slot;
  uint8_t attnSlot;         // its spot on the deck's "Needs you" grid, 1..16; 0 = not there (attention.h)
  char title[40];
  char aiTitle[56];
  Species species;
  Status status;
  int64_t statusSince;      // epoch seconds, 0 when unknown
  char model[16];
  char effort[12];          // reasoning effort of the latest turn ("high"), "" when unknown
  char actTool[16];         // empty when the agent has no current tool
  char actDetail[72];
  char waitKind[12];
  char waitTitle[96];
  char waitDetail[192];
  char errMsg[56];
  // CARD: the last prompt the agent was given; once it has finished (idle or
  // exited) with an answer, that answer instead (lastIsAnswer), as the deck shows it.
  char lastPrompt[PANEL_LAST_PROMPT];
  bool lastIsAnswer;
  int64_t lastAt;           // epoch seconds: when it answered, or its latest message; 0 when unknown
  char account[16];         // TILE: its Claude account's name; "" while only one is set up
  uint8_t accountColor;     // index into kHatColors
  // TILE, multi-machine: its machine's letter (the name's first, upper case;
  // 0 on a deck of one), that machine's colour (0..7, kMachineRgb in
  // deck_ui.h), remote (it runs on another machine) and gone (that machine
  // is out of reach: this is its last known state, drawn grey).
  char machineLetter;
  uint8_t machineColor;
  bool remote, gone;
  uint64_t tokensOut;      // NUMBERS: output tokens
  uint64_t cacheRead;       // NUMBERS: cache-read tokens
  uint32_t ctxUsed, ctxWindow;
  float costUsd;
  uint16_t turns;
  bool unseen, external;
  uint8_t subagents;
  uint8_t hat;              // 0 = no hat, else 1 + index into kHatShapes
  uint8_t hatColor;         // index into kHatColors
  // For the grid and the card (the 1.47" layout doesn't draw these).
  ToolKind tool;
  bool focused, lost, resumable;
  char subTool[16];         // the first working subagent's tool, for its corner critter
  uint8_t subCount;         // subagents kept in subs (CARD), at most kMaxSubs
  Subagent subs[kMaxSubs];
  char folder[32];
  char branch[32];
  char promptId[16];        // Agent.waiting.id, sent back in Answer
  char promptCtx[96];       // Prompt.context, e.g. "bash · ~/dev/infra"
  uint8_t optCount;
  Option opts[kMaxOptions];
  deck_pet_t pet;           // its pet while Agent pets is on (pet.has); drawn in place of the critter (sprites.h)
};

// Usage limits (Limits frames, FIELDS_LIMITS): one account in one tool, the
// week first. link.options: 4 sets of 4 windows, names and labels of 16.
constexpr int kMaxLimitSets = 4, kMaxLimitWindows = 4;
enum class LimitLevel : uint8_t { Ok, Near, Low, Out };

struct LimitWin {
  char label[16];           // "week", "Fable week", "spend"
  uint8_t used;             // percent, at most 255
  int64_t resetsAt;         // epoch seconds, 0 when unknown
  LimitLevel level;
  bool hit, stale;          // stale: reset since the last report, used not known
  bool out() const { return level == LimitLevel::Out && !stale; }
  bool hot() const { return !stale && level != LimitLevel::Ok; }
};

struct LimitSet {
  ToolKind tool;
  char account[16];         // "" with one account, and for Codex
  uint8_t count;
  LimitWin win[kMaxLimitWindows];
};

struct Fleet {
  char server[32];
  int64_t serverTime;       // epoch seconds: the deck's clock (deck_model.h keeps it current)
  int32_t utcOffset;        // the deck's local time minus UTC, seconds (Server.utc_offset_s)
  uint8_t count;            // agents kept, at most kMaxAgents
  uint16_t total;           // agents on the deck
  Agent agents[kMaxAgents]; // ordered by slot
  uint8_t limitCount;       // usage limits known (0: none reported, or an older deck)
  LimitSet limits[kMaxLimitSets];
};

// The deck has another machine's agents: only then does a board show
// machines (multiMachine in rules/machines.dart and rules/machines.js).
static inline bool multiMachine(const Fleet& f) {
  for (int i = 0; i < f.count; i++)
    if (f.agents[i].remote) return true;
  return false;
}

// Bounded copy that never cuts inside a UTF-8 sequence.
static inline void copyUtf8(char* dst, size_t cap, const char* src) {
  if (!cap) return;
  size_t n = src ? strlen(src) : 0;
  if (n >= cap) {
    n = cap - 1;
    while (n > 0 && ((unsigned char)src[n] & 0xC0) == 0x80) n--;
  }
  if (n) memcpy(dst, src, n);
  dst[n] = '\0';
}

// copyUtf8, then newlines and tabs become spaces: every field is drawn on one line.
static inline void copyLine(char* dst, size_t cap, const char* src) {
  copyUtf8(dst, cap, src);
  for (char* p = dst; *p; p++)
    if ((unsigned char)*p < 0x20) *p = ' ';
}
