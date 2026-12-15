#pragma once
// Native USB CDC byte stream for Deck Link on the Guition JC8012P4A1.
//
// The JC8012P4A1's top USB-C ("USB Full Speed") is wired to the ESP32-P4's
// USB Serial/JTAG peripheral. It enumerates on the Mac as 303a:1001 and is
// the port `agentctl link add/check` uses. We take it over as a raw byte pipe
// (console stays on the bottom USB-UART/CH340 port). The deck-link core owns
// framing; this module only moves bytes.

#include <stddef.h>
#include <stdint.h>

#include "esp_err.h"

// Installs the USB Serial/JTAG driver. No callback: the link task polls read.
esp_err_t usb_cdc_link_init(void);

// Non-blocking-ish read; returns bytes read (0 when nothing arrived yet).
int usb_cdc_link_read(uint8_t *buf, size_t len, uint32_t timeout_ms);

// Writes as many bytes as the USB Serial/JTAG TX FIFO accepts.
size_t usb_cdc_link_write(const uint8_t *data, size_t len, void *ctx);

bool usb_cdc_link_connected(void);
