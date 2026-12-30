#pragma once
// What grid_app.h needs from the chip, on ESP32 and on the RP2350 (arduino-pico):
// memory, a restart, and the numbers the debug report prints. Arduino only.
//
// On ESP32 a board's big blocks (the frame, the fleet) go in PSRAM and a strip
// in fast internal RAM, as before. The RP2350 has one 520 KB heap and no PSRAM:
// every allocation comes from it, and "PSRAM free" is 0.
#if defined(ARDUINO)
#include <Arduino.h>

#include <stdlib.h>

#if defined(ARDUINO_ARCH_ESP32)
#include <esp_heap_caps.h>
#elif defined(ARDUINO_ARCH_RP2040)
#include <malloc.h>
#endif

namespace panel_port {

// A big block (a frame, the fleet): PSRAM on ESP32 (nullptr without it), the heap elsewhere.
static inline void* bigMalloc(size_t n) {
#if defined(ARDUINO_ARCH_ESP32)
  return heap_caps_malloc(n, MALLOC_CAP_SPIRAM);
#else
  return malloc(n);
#endif
}

static inline void* bigCalloc(size_t count, size_t size) {
#if defined(ARDUINO_ARCH_ESP32)
  return heap_caps_calloc(count, size, MALLOC_CAP_SPIRAM);
#else
  return calloc(count, size);
#endif
}

// A block the CPU draws into often (a strip): internal RAM on ESP32.
static inline void* fastMalloc(size_t n) {
#if defined(ARDUINO_ARCH_ESP32)
  return heap_caps_malloc(n, MALLOC_CAP_INTERNAL | MALLOC_CAP_8BIT);
#else
  return malloc(n);
#endif
}

[[noreturn]] static inline void restart() {
#if defined(ARDUINO_ARCH_ESP32)
  ESP.restart();
#elif defined(ARDUINO_ARCH_RP2040)
  rp2040.reboot();
#endif
  for (;;) {
  }
}

// Board memory, for the debug report.
static inline unsigned psramFree() {
#if defined(ARDUINO_ARCH_ESP32)
  return (unsigned)ESP.getFreePsram();
#else
  return 0;
#endif
}

static inline unsigned heapFree() {
#if defined(ARDUINO_ARCH_ESP32)
  return (unsigned)heap_caps_get_free_size(MALLOC_CAP_INTERNAL);
#elif defined(ARDUINO_ARCH_RP2040)
  return (unsigned)rp2040.getFreeHeap();
#else
  return 0;
#endif
}

static inline unsigned heapMinFree() {
#if defined(ARDUINO_ARCH_ESP32)
  return (unsigned)heap_caps_get_minimum_free_size(MALLOC_CAP_INTERNAL);
#else
  return 0;   // not tracked
#endif
}

static inline unsigned heapLargest() {
#if defined(ARDUINO_ARCH_ESP32)
  return (unsigned)heap_caps_get_largest_free_block(MALLOC_CAP_INTERNAL);
#else
  return 0;   // not tracked
#endif
}

}  // namespace panel_port

#endif  // ARDUINO
