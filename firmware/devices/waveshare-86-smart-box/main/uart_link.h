#pragma once

#include <stddef.h>
#include <stdint.h>
#include "esp_err.h"

#ifdef __cplusplus
extern "C" {
#endif

esp_err_t uart_link_init(void);
int uart_link_read(uint8_t *buf, size_t max_len, uint32_t timeout_ms);
size_t uart_link_write(const uint8_t *data, size_t len, void *user);

#ifdef __cplusplus
}
#endif
