#pragma once

#include <stdbool.h>
#include <stdint.h>
#include "esp_err.h"

#ifdef __cplusplus
extern "C" {
#endif

esp_err_t touch_jc_init(void);

// Reads the primary touch point mapped to 1280x800 landscape coordinates.
bool touch_jc_read(int *x, int *y);

#ifdef __cplusplus
}
#endif
