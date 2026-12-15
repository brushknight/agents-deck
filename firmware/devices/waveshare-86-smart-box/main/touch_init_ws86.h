#pragma once

#include <stdbool.h>
#include "esp_err.h"

#ifdef __cplusplus
extern "C" {
#endif

esp_err_t touch_ws86_init(void);
bool touch_ws86_read(int *x, int *y);

#ifdef __cplusplus
}
#endif
