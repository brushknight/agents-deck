# Guition JC8012P4A1 (ESP32-P4) - agents-deck Deck Link client
cmake_minimum_required(VERSION 3.16)

# Reuse the deck-link ESP-IDF component (C core, no Arduino) from this repo.
set(EXTRA_COMPONENT_DIRS
    "${CMAKE_CURRENT_LIST_DIR}/../../deck-link"
    "${CMAKE_CURRENT_LIST_DIR}/../p4-common"
)

include($ENV{IDF_PATH}/tools/cmake/project.cmake)
project(agents_deck_jc8012p4a1)
