#pragma once
#include "layout_big.h"
#include "font_round.h"

// The desk panel's dimensions, using the shared bitmap fonts.
static inline BigSpec specP4() {
  BigSpec s = specBig480();
  s.name = "p4-720";
  s.w = s.h = 720;
  s.k = 1;
  s.title = &FONT_R30B;
  s.heading = &FONT_Q24B;
  s.body = &FONT_B20;
  s.text = &FONT_Q16;
  s.label = &FONT_M13;
  s.tileTitle = &FONT_Q16;
  s.tileMeta = &FONT_M13;
  s.tileScale = 5;
  s.subScale = 2;
  s.cardScale = 3;
  s.crewScale = 2;
  s.noticeScale = 7;
  return s;
}
