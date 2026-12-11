#include <assert.h>
#include <algorithm>
#include <vector>
#ifdef _WIN32
#include <time.h>
static tm* gmtime_r(const time_t* value, tm* result) {
  return gmtime_s(result, value) == 0 ? result : nullptr;
}
#endif
#include "layout.h"
#include "../../../panel-core/sim/fixture.h"

int main() {
  static DeckFleet data;
  assert(fixture::load("docs/fixtures/state.json", data));
  const BigSpec spec = specP4();
  const BigPanel layout(spec);
  const size_t pixels = size_t(spec.w) * spec.h;
  const size_t pad = 2 * spec.w;
  std::vector<uint16_t> memory(pixels + 2 * pad, 0xdead);
  Canvas canvas{memory.data() + pad, spec.w, spec.h};
  for (LinkState link : {LinkState::Connecting, LinkState::Unapproved, LinkState::Live, LinkState::Lost}) {
    for (DeckScope scope : {DeckScope::View, DeckScope::Act, DeckScope::Admin}) {
      PanelUi ui;
      PanelInput input{&data.fleet, link, "panel-000001", scope, 450, data.fleet.serverTime, &ui, 0};
      for (int i = 0; i < data.fleet.count; ++i) {
        bigOpen(ui, data.fleet, i);
        for (Screen screen : {Screen::Home, Screen::Card, Screen::Prompt}) {
          ui.screen = screen;
          layout.draw(canvas, input);
          assert(std::all_of(memory.begin(), memory.begin() + pad, [](uint16_t p) { return p == 0xdead; }));
          assert(std::all_of(memory.end() - pad, memory.end(), [](uint16_t p) { return p == 0xdead; }));
        }
      }
    }
  }
  // All sixteen physical touch targets select the agent in that slot at 720px.
  static Fleet fleet{};
  fleet.count = fleet.total = 16;
  for (int i = 0; i < 16; ++i) {
    Agent& a = fleet.agents[i];
    snprintf(a.id, sizeof a.id, "a%d", i);
    a.slot = i;
    a.status = Status::Idle;
  }
  const BigGrid grid = bigGrid(spec, 1);
  for (int i = 0; i < 16; ++i) {
    PanelUi ui;
    const Rect cell = bigCell(grid, i);
    const int x = cell.x + cell.w / 2, y = cell.y + cell.h / 2;
    const PanelHit hit = bigHit(spec, ui, fleet, x, y, DeckScope::Act);
    assert(hit.kind == Hit::Tile && hit.agent == i);
    layout.touch(ui, fleet, true, x, y, DeckScope::Act, 100);
    layout.touch(ui, fleet, false, x, y, DeckScope::Act, 180);
    assert(ui.screen == Screen::Card && strcmp(ui.openId, fleet.agents[i].id) == 0);
  }
  puts("p4 layout: all screens stay in frame; all 16 touch targets open their agent");
}
