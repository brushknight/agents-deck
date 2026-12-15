#pragma once

#include <stdbool.h>
#include <stdint.h>
#include "deck_link.h"
#include "esp_err.h"

#ifdef __cplusplus
extern "C" {
#endif

typedef bool (*p4_usb_online_fn)(void);

// Initializes NVS, ESP-Hosted Wi-Fi (ESP32-C6 over SDIO), mDNS, and the background
// TLS 1.3 Deck Link task. `base_cfg` is copied and used for the Wi-Fi Deck Link
// session whenever USB is offline and a paired cert + Wi-Fi credentials exist.
esp_err_t p4_net_link_init(const deck_link_config_t *base_cfg, p4_usb_online_fn usb_online);

// Hooks to wire into the board's USB Deck Link callbacks:
void p4_net_link_on_usb_welcome(deck_link_t *usb_link, const char *device_name, bool approved);
void p4_net_link_on_cert_issued(deck_link_t *usb_link, uint32_t seq, const agentsdeck_link_v1_CertIssued *cert);
uint32_t p4_net_link_on_wifi_config(deck_link_t *usb_link, const char *ssid, const char *password, bool forget);
void p4_net_link_poll_usb(deck_link_t *usb_link);

// True while the Wi-Fi TLS 1.3 Deck Link session is connected and online.
bool p4_net_link_wifi_online(void);

// Queue/send actions on the Wi-Fi Deck Link session when USB is offline.
uint32_t p4_net_link_answer(const char *agent_id, const char *prompt_id, const char *key);
uint32_t p4_net_link_focus(const char *agent_id);
uint32_t p4_net_link_interrupt(const char *agent_id);

#ifdef __cplusplus
}
#endif
