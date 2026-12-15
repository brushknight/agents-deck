#pragma once

#include <stdbool.h>
#include <stdint.h>
#include "esp_err.h"

#ifdef __cplusplus
extern "C" {
#endif

// Logical landscape dimensions presented to LVGL and Deck Link (after 90 deg rotation).
#define JC8012_LANDSCAPE_W 1280
#define JC8012_LANDSCAPE_H 800

esp_err_t display_jc_init(void);
void display_jc_set_brightness(uint8_t percent);

bool display_jc_lock(int32_t timeout_ms);
void display_jc_unlock(void);

#ifdef __cplusplus
}
#endif
