#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/../../../.."
OUT=firmware/devices/waveshare-p4-touch-lcd-4b/.pio/host
mkdir -p "$OUT"
"${CC:-cc}" -std=c99 -Ifirmware/deck-link/src -c firmware/deck-link/src/deck_pet.c -o "$OUT/pet.o"
"${CXX:-c++}" -std=c++17 -Wall -Wextra -Werror \
  -Ifirmware/devices/waveshare-p4-touch-lcd-4b/src -Ifirmware/panel-core/src \
  -Ifirmware/deck-link/src -Ifirmware/deck-link/src/proto \
  firmware/devices/waveshare-p4-touch-lcd-4b/tests/test_layout.cpp "$OUT/pet.o" -o "$OUT/layout"
"$OUT/layout"
