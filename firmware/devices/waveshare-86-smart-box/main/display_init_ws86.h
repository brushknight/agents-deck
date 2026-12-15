#pragma once

#include <stdbool.h>
#include <stdint.h>
#include "esp_err.h"

#ifdef __cplusplus
extern "C" {
#endif

esp_err_t display_ws86_init(void);
void display_ws86_set_brightness(uint8_t percent);

bool display_ws86_lock(int32_t timeout_ms);
void display_ws86_unlock(void);

#ifdef __cplusplus
}
#endif
