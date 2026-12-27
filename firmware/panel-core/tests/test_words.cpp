// The boards say the web's and Flutter's status words: every agent in
// testdata/ui/agents.json goes through sim/fixture.h as the deck would send
// it, and its tile line (metaLine, deck_ui.h) and pills (layout_big.h,
// layout_square.h) must be the ones in testdata/ui/words.json. What the
// boards can't say, or say in their own shorter way, is listed in kGaps; a
// gap that closes fails the test until its line goes.
#include <assert.h>
#include <stdio.h>
#include <string.h>

#include <string>

#include "../sim/fixture.h"
#include "layout_big.h"
#include "layout_square.h"

// Where a board says something else than words.json, and why. Only shrinks.
struct Gap {
  const char *agent, *field, *board, *why;
};
static const Gap kGaps[] = {
    // Deck Link sends the status as an enum: a status the board doesn't
    // know arrives as unknown, never as its word ("paused").
    {"status-unknown", "tile", "done \xC2\xB7 10m ago", "unknown status: Deck Link sends an enum"},
    {"status-unknown", "pill/big", "idle \xC2\xB7 10m", "unknown status: Deck Link sends an enum"},
    // The square card's pill is its own compact design: no question
    // context, no age once ended, "lost" for lost with tmux, the age alone
    // for an unknown status.
    {"waiting-question-options", "pill/square", "needs you \xC2\xB7 2m", "square pill: compact design"},
    {"exited-3h", "pill/square", "exited", "square pill: compact design"},
    {"exited-30h", "pill/square", "exited", "square pill: compact design"},
    {"exited-resumable", "pill/square", "exited", "square pill: compact design"},
    {"exited-lost", "pill/square", "lost", "square pill: compact design"},
    {"status-unknown", "pill/square", "10m", "square pill: compact design"},
};
static bool gapUsed[sizeof kGaps / sizeof kGaps[0]];

static int failures = 0;

static void expect(const char* agent, const char* field, const char* got, const char* want) {
  for (size_t i = 0; i < sizeof kGaps / sizeof kGaps[0]; i++) {
    if (strcmp(kGaps[i].agent, agent) || strcmp(kGaps[i].field, field)) continue;
    gapUsed[i] = true;
    if (!strcmp(got, want)) {
      fprintf(stderr, "%s %s: the board now says \"%s\" as words.json does: delete its line in kGaps\n", agent, field, got);
      failures++;
    } else if (strcmp(got, kGaps[i].board)) {
      fprintf(stderr, "%s %s: the board says \"%s\", kGaps says \"%s\" (%s)\n", agent, field, got, kGaps[i].board,
              kGaps[i].why);
      failures++;
    }
    return;
  }
  if (strcmp(got, want)) {
    fprintf(stderr, "%s %s: the board says \"%s\", testdata/ui/words.json \"%s\"\n", agent, field, got, want);
    failures++;
  }
}

// Each byte sequence is whole UTF-8: no lead byte without its continuation.
static bool wholeUtf8(const char* s) {
  for (const unsigned char* p = (const unsigned char*)s; *p;) {
    int n = *p < 0x80 ? 0 : (*p & 0xE0) == 0xC0 ? 1 : (*p & 0xF0) == 0xE0 ? 2 : (*p & 0xF8) == 0xF0 ? 3 : -1;
    if (n < 0) return false;
    p++;
    for (; n > 0; n--, p++)
      if ((*p & 0xC0) != 0x80) return false;
  }
  return true;
}

// A permission's word is cut at 31 bytes, on a character's edge.
static void permissionCut() {
  Agent a;
  memset(&a, 0, sizeof a);
  a.status = Status::Waiting;
  snprintf(a.waitKind, sizeof a.waitKind, "permission");
  char buf[80];
  struct {
    const char *ctx, *want;
  } cases[] = {
      // 47 x "é" (2 bytes): 15 fit in 31 bytes, not 15 and a half.
      {"\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9"
       "\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9"
       "\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9"
       "\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9",
       "allow \xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9\xC3\xA9"
       "\xC3\xA9\xC3\xA9?"},
      // "a" then 4-byte characters: 1 + 7 x 4 = 29 bytes fit, the 8th doesn't.
      {"a\xF0\x9F\x90\xB1\xF0\x9F\x90\xB1\xF0\x9F\x90\xB1\xF0\x9F\x90\xB1\xF0\x9F\x90\xB1\xF0\x9F\x90\xB1\xF0\x9F\x90\xB1"
       "\xF0\x9F\x90\xB1\xF0\x9F\x90\xB1",
       "allow a\xF0\x9F\x90\xB1\xF0\x9F\x90\xB1\xF0\x9F\x90\xB1\xF0\x9F\x90\xB1\xF0\x9F\x90\xB1\xF0\x9F\x90\xB1"
       "\xF0\x9F\x90\xB1?"},
      // Exactly 31 bytes, and the "·" right after: all of it.
      {"Run a command that is 31 bytes \xC2\xB7 make", "allow run a command that is 31 bytes?"},
      // ASCII past 31 bytes is cut at 31, as before.
      {"Run a command that is longer than thirty-one bytes", "allow run a command that is longer th?"},
      {"  Run command  \xC2\xB7 make", "allow run command?"},
      {"\xC3\x89" "dit \xC2\xB7 notes", "allow \xC3\x89" "dit?"},   // only ASCII is lower-cased
      {"", "allow?"},
  };
  for (const auto& c : cases) {
    snprintf(a.promptCtx, sizeof a.promptCtx, "%s", c.ctx);
    metaLine(a, 0, buf, sizeof buf);
    if (!wholeUtf8(buf) || strcmp(buf, c.want)) {
      fprintf(stderr, "permission \"%s\": \"%s\", want \"%s\"\n", c.ctx, buf, c.want);
      failures++;
    }
  }
}

// What a tile shows of its machine (testdata/ui/machines.json, which the web
// and the Flutter deck check too): its letter, its colour, whether its
// machine is out of reach, and its second line then.
static void machines(const fixture::Json& agents, int64_t now) {
  using fixture::Json;
  Json want;
  assert(fixture::parse(fixture::slurp(UI_DIR "/machines.json"), want));
  if (strcmp(want["away"].str(), DECK_AWAY_WORD)) {
    fprintf(stderr, "machines.json says \"%s\" for out of reach, the boards \"%s\"\n", want["away"].str(), DECK_AWAY_WORD);
    failures++;
  }
  static Fleet f;
  memset(&f, 0, sizeof f);
  size_t seen = 0;
  for (const Json& j : agents["agents"].a) {
    static agentsdeck_link_v1_Agent link;
    fixture::agentToLink(j, link);
    Agent& a = f.agents[f.count < kMaxAgents ? f.count++ : kMaxAgents - 1];
    agentFromLink(link, a);
    const Json& w = want["agents"][j["id"].str()];
    if (w.kind != Json::Obj) {
      if (a.machineLetter) {
        fprintf(stderr, "%s: a machine letter, not in machines.json\n", j["id"].str());
        failures++;
      }
      continue;
    }
    seen++;
    char tile[80], letter[2] = {a.machineLetter, 0};
    tileLine(a, now, tile, sizeof tile);
    expect(j["id"].str(), "machine letter", letter, w["letter"].str());
    expect(j["id"].str(), "machine tile", tile, w["tile"].str());
    if (a.machineColor != (uint8_t)w["color"].num() || a.gone != w["away"].truthy()) {
      fprintf(stderr, "%s: colour %u gone %d, machines.json colour %d away %d\n", j["id"].str(), (unsigned)a.machineColor,
              (int)a.gone, (int)w["color"].num(), (int)w["away"].truthy());
      failures++;
    }
  }
  if (seen != want["agents"].o.size()) {
    fprintf(stderr, "machines.json: %zu agents, %zu in agents.json\n", want["agents"].o.size(), seen);
    failures++;
  }
  if (multiMachine(f) != want["multiMachine"].truthy()) {
    fprintf(stderr, "multiMachine: the board says %d\n", (int)multiMachine(f));
    failures++;
  }
}

int main() {
  using fixture::Json;
  Json agents, words;
  assert(fixture::parse(fixture::slurp(UI_DIR "/agents.json"), agents));
  assert(fixture::parse(fixture::slurp(UI_DIR "/words.json"), words));
  assert(agents["agents"].kind == Json::Arr && words["agents"].kind == Json::Obj);
  const int64_t now = parseIso8601(agents["server"]["time"].str());
  assert(now > 0 && !strcmp(words["now"].str(), agents["server"]["time"].str()));

  int n = 0;
  for (const Json& j : agents["agents"].a) {
    const char* id = j["id"].str();
    const Json& want = words["agents"][id];
    if (want.kind != Json::Obj) {
      fprintf(stderr, "%s: not in words.json\n", id);
      failures++;
      continue;
    }
    // As the deck sends it (TILE | CARD | PROMPT | NUMBERS), as the board keeps it.
    static agentsdeck_link_v1_Agent link;
    fixture::agentToLink(j, link);
    Agent a;
    agentFromLink(link, a);
    // The callers' buffer sizes: the tile's meta 80, the square card's pill 224.
    char tile[80], big[224], square[224];
    metaLine(a, now, tile, sizeof tile);
    big_detail::pillLabel(a, now, big, sizeof big);
    square_detail::pillLabel(a, now, square, sizeof square);
    expect(id, "tile", tile, want["tile"].str());
    expect(id, "pill/big", big, want["pill"].str());
    expect(id, "pill/square", square, want["pill"].str());
    n++;
  }
  assert(n == (int)words["agents"].o.size());
  assert(n >= 20);
  for (size_t i = 0; i < sizeof kGaps / sizeof kGaps[0]; i++) {
    if (!gapUsed[i]) {
      fprintf(stderr, "kGaps: %s %s matches no agent in agents.json: delete its line\n", kGaps[i].agent, kGaps[i].field);
      failures++;
    }
  }
  machines(agents, now);
  permissionCut();
  if (failures) {
    fprintf(stderr, "%d status word(s) differ\n", failures);
    return 1;
  }
  return 0;
}
