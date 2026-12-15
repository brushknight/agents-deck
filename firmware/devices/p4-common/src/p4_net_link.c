#include "p4_net_link.h"

#include <stdio.h>
#include <string.h>

#include "deck_pair.h"
#include "deck_store.h"
#include "deck_tls.h"

#if !DECK_LINK_HAS_TLS13
#error "p4_net_link requires DECK_LINK_HAS_TLS13=1 (enable CONFIG_MBEDTLS_SSL_PROTO_TLS1_3 and CONFIG_MBEDTLS_X509_CREATE_C/CONFIG_MBEDTLS_X509_CSR_WRITE_C)"
#endif
#include "esp_event.h"
#include "esp_hosted.h"
#include "esp_hosted_ota.h"
#include "esp_log.h"
#include "esp_netif.h"
#include "esp_system.h"
#include "esp_wifi.h"
#include "freertos/FreeRTOS.h"
#include "freertos/queue.h"
#include "freertos/semphr.h"
#include "freertos/task.h"
#include "lwip/inet.h"
#include "mdns.h"
#include "nvs.h"

extern const uint8_t _binary_network_adapter_esp32c6_3_1_0_bin_start[];
extern const uint8_t _binary_network_adapter_esp32c6_3_1_0_bin_end[];

#define C6_TARGET_MAJOR 3
#define C6_TARGET_MINOR 1
#define C6_TARGET_PATCH 0
#define C6_OTA_NVS_KEY  "c6_ota_tried"

static const char *TAG = "p4_net_link";

static deck_link_config_t s_base_cfg;
static p4_usb_online_fn s_usb_online = NULL;
static deck_kv_t s_kv;
static bool s_kv_ok = false;

static deck_cert_t s_cert;
static deck_wifi_t s_wifi;
static deck_pairing_t s_pairing;

static SemaphoreHandle_t s_lock = NULL;
static bool s_wifi_started = false;
static bool s_has_ip = false;
static bool s_wifi_connect_requested = false;
static char s_ip_str[16] = "";
static int32_t s_rssi = 0;
static agentsdeck_link_v1_WifiState s_wifi_state = agentsdeck_link_v1_WifiState_WIFI_NOT_SET;
static volatile bool s_usb_status_dirty = false;

static deck_tls_t s_tls;
static deck_link_t s_wifi_link;
static bool s_wifi_link_active = false;
static QueueHandle_t s_wifi_actions = NULL;

typedef struct {
    uint8_t kind; // 1=answer, 2=focus, 3=interrupt
    char agent_id[16];
    char prompt_id[20];
    char key[12];
} wifi_act_t;

static void apply_wifi_creds_locked(void)
{
    if (!s_wifi_started || !s_wifi.ssid[0]) return;

    wifi_config_t wc = {0};
    size_t slen = strnlen(s_wifi.ssid, sizeof(wc.sta.ssid));
    size_t plen = strnlen(s_wifi.password, sizeof(wc.sta.password));
    memcpy(wc.sta.ssid, s_wifi.ssid, slen);
    memcpy(wc.sta.password, s_wifi.password, plen);
    wc.sta.threshold.authmode = s_wifi.password[0] ? WIFI_AUTH_WPA2_PSK : WIFI_AUTH_OPEN;

    esp_wifi_disconnect();
    if (esp_wifi_set_config(WIFI_IF_STA, &wc) == ESP_OK) {
        s_wifi_connect_requested = true;
        s_wifi_state = agentsdeck_link_v1_WifiState_WIFI_JOINING;
        s_usb_status_dirty = true;
        esp_wifi_connect();
        ESP_LOGI(TAG, "Connecting to Wi-Fi SSID '%s'...", s_wifi.ssid);
    }
}

static void fill_net_status_locked(agentsdeck_link_v1_NetStatus *s, agentsdeck_link_v1_Transport transport)
{
    *s = (agentsdeck_link_v1_NetStatus)agentsdeck_link_v1_NetStatus_init_zero;
    s->transport = transport;
    s->has_cert = deck_cert_valid(&s_cert);
    s->ble = agentsdeck_link_v1_BleState_BLE_UNSUPPORTED;
    s->uplink = agentsdeck_link_v1_Uplink_UPLINK_AUTO;
    snprintf(s->ssid, sizeof(s->ssid), "%s", s_wifi.ssid);

    if (!s_wifi.ssid[0]) {
        s->wifi = agentsdeck_link_v1_WifiState_WIFI_NOT_SET;
        return;
    }

    if (transport == agentsdeck_link_v1_Transport_TRANSPORT_WIFI) {
        s->wifi = agentsdeck_link_v1_WifiState_WIFI_CONNECTED;
        snprintf(s->ip, sizeof(s->ip), "%s", s_ip_str);
        s->rssi = s_rssi;
        return;
    }

    if (s_has_ip) {
        s->wifi = agentsdeck_link_v1_WifiState_WIFI_IDLE;
        snprintf(s->ip, sizeof(s->ip), "%s", s_ip_str);
        s->rssi = s_rssi;
    } else {
        s->wifi = s_wifi_state;
    }
}

static void on_wifi_event(void *arg, esp_event_base_t base, int32_t id, void *data)
{
    (void)arg;
    if (base == WIFI_EVENT && id == WIFI_EVENT_STA_START) {
        s_wifi_started = true;
        xSemaphoreTake(s_lock, portMAX_DELAY);
        apply_wifi_creds_locked();
        xSemaphoreGive(s_lock);
    } else if (base == WIFI_EVENT && id == WIFI_EVENT_STA_DISCONNECTED) {
        wifi_event_sta_disconnected_t *ev = (wifi_event_sta_disconnected_t *)data;
        uint8_t reason = ev ? ev->reason : 0;
        s_has_ip = false;
        s_ip_str[0] = '\0';
        s_rssi = 0;
        if (reason == WIFI_REASON_NO_AP_FOUND) {
            s_wifi_state = agentsdeck_link_v1_WifiState_WIFI_NO_NETWORK;
        } else if (reason == WIFI_REASON_AUTH_FAIL ||
                   reason == WIFI_REASON_4WAY_HANDSHAKE_TIMEOUT ||
                   reason == WIFI_REASON_HANDSHAKE_TIMEOUT ||
                   reason == WIFI_REASON_MIC_FAILURE) {
            s_wifi_state = agentsdeck_link_v1_WifiState_WIFI_WRONG_PASSWORD;
        } else {
            s_wifi_state = agentsdeck_link_v1_WifiState_WIFI_FAILED;
        }
        s_usb_status_dirty = true;
        ESP_LOGW(TAG, "Wi-Fi disconnected (reason=%u)", (unsigned)reason);
        if (s_wifi_connect_requested) {
            vTaskDelay(pdMS_TO_TICKS(1000));
            esp_wifi_connect();
        }
    } else if (base == IP_EVENT && id == IP_EVENT_STA_GOT_IP) {
        ip_event_got_ip_t *ev = (ip_event_got_ip_t *)data;
        snprintf(s_ip_str, sizeof(s_ip_str), IPSTR, IP2STR(&ev->ip_info.ip));
        wifi_ap_record_t ap = {0};
        s_rssi = (esp_wifi_sta_get_ap_info(&ap) == ESP_OK) ? ap.rssi : 0;
        s_has_ip = true;
        s_wifi_state = agentsdeck_link_v1_WifiState_WIFI_IDLE;
        s_usb_status_dirty = true;
        ESP_LOGI(TAG, "Wi-Fi connected, IP=%s rssi=%d", s_ip_str, (int)s_rssi);
    }
}

static bool resolve_mdns_host(const char *host, char *out_ip, size_t out_cap)
{
    if (!host || !host[0]) return false;
    size_t len = strlen(host);
    if (len <= 6 || strcmp(host + len - 6, ".local") != 0) {
        return false;
    }

    char name[64];
    size_t stem = len - 6;
    if (stem >= sizeof(name)) return false;
    memcpy(name, host, stem);
    name[stem] = '\0';

    esp_ip4_addr_t addr = {0};
    if (mdns_query_a(name, 2000, &addr) == ESP_OK) {
        snprintf(out_ip, out_cap, IPSTR, IP2STR(&addr));
        return true;
    }
    return false;
}

static void ensure_c6_firmware_310(void)
{
    esp_hosted_coprocessor_fwver_t fw = {0};
    esp_err_t fw_err = ESP_FAIL;
    for (int i = 0; i < 5; i++) {
        fw_err = esp_hosted_get_coprocessor_fwversion(&fw);
        if (fw_err == ESP_OK) break;
        vTaskDelay(pdMS_TO_TICKS(500));
    }

    if (fw_err == ESP_OK &&
        fw.major1 == C6_TARGET_MAJOR &&
        fw.minor1 == C6_TARGET_MINOR &&
        fw.patch1 == C6_TARGET_PATCH) {
        nvs_handle_t nh;
        if (nvs_open("decklink", NVS_READWRITE, &nh) == ESP_OK) {
            nvs_erase_key(nh, C6_OTA_NVS_KEY);
            nvs_commit(nh);
            nvs_close(nh);
        }
        ESP_LOGI(TAG, "ESP32-C6 coprocessor firmware %u.%u.%u OK",
                 (unsigned)fw.major1, (unsigned)fw.minor1, (unsigned)fw.patch1);
        return;
    }

    uint8_t tried = 0;
    nvs_handle_t nh;
    if (nvs_open("decklink", NVS_READWRITE, &nh) == ESP_OK) {
        (void)nvs_get_u8(nh, C6_OTA_NVS_KEY, &tried);
        if (tried) {
            nvs_erase_key(nh, C6_OTA_NVS_KEY);
            nvs_commit(nh);
            nvs_close(nh);
            ESP_LOGW(TAG, "ESP32-C6 OTA already attempted on previous boot (fw=%u.%u.%u); skipping",
                     (unsigned)fw.major1, (unsigned)fw.minor1, (unsigned)fw.patch1);
            return;
        }
        nvs_set_u8(nh, C6_OTA_NVS_KEY, 1);
        nvs_commit(nh);
        nvs_close(nh);
    }

    const uint8_t *fw_data = _binary_network_adapter_esp32c6_3_1_0_bin_start;
    size_t fw_len = (size_t)(_binary_network_adapter_esp32c6_3_1_0_bin_end -
                             _binary_network_adapter_esp32c6_3_1_0_bin_start);
    ESP_LOGW(TAG, "Updating ESP32-C6 coprocessor firmware (%u.%u.%u -> 3.1.0, %u bytes)...",
             (unsigned)fw.major1, (unsigned)fw.minor1, (unsigned)fw.patch1, (unsigned)fw_len);

    esp_err_t err = esp_hosted_slave_ota_begin();
    if (err != ESP_OK) {
        ESP_LOGW(TAG, "esp_hosted_slave_ota_begin failed: %s", esp_err_to_name(err));
        return;
    }

    size_t offset = 0;
    const size_t chunk_max = (size_t)EH_HOST_CP_OTA_CHUNK_MAX;
    while (offset < fw_len) {
        size_t chunk = (fw_len - offset > chunk_max) ? chunk_max : (fw_len - offset);
        err = esp_hosted_slave_ota_write((uint8_t *)(fw_data + offset), (uint32_t)chunk);
        if (err != ESP_OK) {
            ESP_LOGW(TAG, "esp_hosted_slave_ota_write failed at %u: %s",
                     (unsigned)offset, esp_err_to_name(err));
            (void)esp_hosted_slave_ota_end();
            return;
        }
        offset += chunk;
    }

    err = esp_hosted_slave_ota_end();
    if (err != ESP_OK) {
        ESP_LOGW(TAG, "esp_hosted_slave_ota_end failed: %s", esp_err_to_name(err));
        return;
    }

    bool can_activate = (fw_err != ESP_OK) || (fw.major1 > 2U) || (fw.major1 == 2U && fw.minor1 > 5U);
    if (can_activate) {
        err = esp_hosted_slave_ota_activate();
        if (err != ESP_OK) {
            ESP_LOGW(TAG, "esp_hosted_slave_ota_activate failed: %s", esp_err_to_name(err));
            return;
        }
    }

    ESP_LOGW(TAG, "ESP32-C6 3.1.0 OTA complete; rebooting host");
    vTaskDelay(pdMS_TO_TICKS(200));
    esp_restart();
}

static void wifi_link_task(void *arg)
{
    (void)arg;
    uint8_t buf[512];

    ensure_c6_firmware_310();

    for (;;) {
        if ((s_usb_online && s_usb_online()) || !s_has_ip || !deck_cert_valid(&s_cert)) {
            vTaskDelay(pdMS_TO_TICKS(500));
            continue;
        }

        deck_cert_t cert_copy;
        xSemaphoreTake(s_lock, portMAX_DELAY);
        cert_copy = s_cert;
        xSemaphoreGive(s_lock);

        if (!deck_cert_valid(&cert_copy)) {
            vTaskDelay(pdMS_TO_TICKS(1000));
            continue;
        }

        deck_tls_err_t err = DECK_TLS_CONNECT;
        for (uint8_t i = 0; i < cert_copy.host_count; i++) {
            const char *host = cert_copy.hosts[i];
            if (!host[0]) continue;
            char resolved[32] = {0};
            const char *addr = resolve_mdns_host(host, resolved, sizeof(resolved)) ? resolved : NULL;

            ESP_LOGI(TAG, "Dialing Deck over Wi-Fi TLS 1.3: %s:%u%s%s",
                     host, (unsigned)cert_copy.port,
                     addr ? " -> " : "", addr ? addr : "");
            err = deck_tls_open(&s_tls, &cert_copy, host, addr, 5000);
            if (err == DECK_TLS_OK) break;
            deck_tls_close(&s_tls);
        }

        if (err != DECK_TLS_OK) {
            ESP_LOGW(TAG, "Wi-Fi Deck Link connect failed: %s", deck_tls_strerror(err));
            if (err == DECK_TLS_CERT_REJECTED && s_kv_ok) {
                xSemaphoreTake(s_lock, portMAX_DELAY);
                memset(&s_cert, 0, sizeof(s_cert));
                deck_store_clear_cert(&s_kv);
                xSemaphoreGive(s_lock);
            }
            vTaskDelay(pdMS_TO_TICKS(3000));
            continue;
        }

        deck_link_config_t wcfg = s_base_cfg;
        wcfg.write = deck_tls_write;
        wcfg.user = &s_tls;
        deck_link_init(&s_wifi_link, &wcfg);
        s_wifi_link_active = true;
        deck_link_begin(&s_wifi_link);
        {
            agentsdeck_link_v1_NetStatus ns;
            xSemaphoreTake(s_lock, portMAX_DELAY);
            fill_net_status_locked(&ns, agentsdeck_link_v1_Transport_TRANSPORT_WIFI);
            xSemaphoreGive(s_lock);
            (void)deck_net_status(&s_wifi_link, &ns);
        }
        ESP_LOGI(TAG, "Wi-Fi Deck Link session opened");

        while (s_has_ip && !(s_usb_online && s_usb_online())) {
            int n = deck_tls_read_wait(&s_tls, buf, sizeof(buf), 20);
            if (n > 0) {
                deck_link_feed(&s_wifi_link, buf, (size_t)n);
            } else if (n < 0) {
                break;
            }
            wifi_act_t wa;
            while (s_wifi_actions && xQueueReceive(s_wifi_actions, &wa, 0) == pdTRUE) {
                if (wa.kind == 1) (void)deck_answer(&s_wifi_link, wa.agent_id, wa.prompt_id, wa.key);
                else if (wa.kind == 2) (void)deck_focus(&s_wifi_link, wa.agent_id);
                else if (wa.kind == 3) (void)deck_interrupt(&s_wifi_link, wa.agent_id);
            }
            deck_link_poll(&s_wifi_link);
        }

        s_wifi_link_active = false;
        deck_tls_close(&s_tls);
        if (s_base_cfg.on_offline && !(s_usb_online && s_usb_online())) {
            s_base_cfg.on_offline(&s_wifi_link);
        }
        vTaskDelay(pdMS_TO_TICKS(1000));
    }
}

esp_err_t p4_net_link_init(const deck_link_config_t *base_cfg, p4_usb_online_fn usb_online)
{
    if (!base_cfg) return ESP_ERR_INVALID_ARG;
    s_base_cfg = *base_cfg;
    s_usb_online = usb_online;

    s_lock = xSemaphoreCreateMutex();
    s_wifi_actions = xQueueCreate(8, sizeof(wifi_act_t));
    if (!s_lock || !s_wifi_actions) return ESP_ERR_NO_MEM;

    s_kv_ok = deck_kv_nvs_open(&s_kv, "decklink");
    if (s_kv_ok) {
        (void)deck_store_load_cert(&s_kv, &s_cert);
        (void)deck_store_load_wifi(&s_kv, &s_wifi);
        if (s_wifi.ssid[0]) {
            s_wifi_state = agentsdeck_link_v1_WifiState_WIFI_JOINING;
        }
        ESP_LOGI(TAG, "NVS loaded: cert=%s ssid='%s'",
                 deck_cert_valid(&s_cert) ? "valid" : "none", s_wifi.ssid);
    } else {
        ESP_LOGW(TAG, "deck_kv_nvs_open failed; Wi-Fi credentials will not persist");
    }

    esp_err_t err = esp_netif_init();
    if (err != ESP_OK && err != ESP_ERR_INVALID_STATE) return err;
    err = esp_event_loop_create_default();
    if (err != ESP_OK && err != ESP_ERR_INVALID_STATE) return err;

    esp_netif_create_default_wifi_sta();

    wifi_init_config_t winit = WIFI_INIT_CONFIG_DEFAULT();
    err = esp_wifi_init(&winit);
    if (err != ESP_OK) {
        ESP_LOGW(TAG, "esp_wifi_init failed (%s); continuing without Wi-Fi", esp_err_to_name(err));
        return err;
    }

    (void)mdns_init();
    ESP_ERROR_CHECK(esp_event_handler_register(WIFI_EVENT, ESP_EVENT_ANY_ID, on_wifi_event, NULL));
    ESP_ERROR_CHECK(esp_event_handler_register(IP_EVENT, IP_EVENT_STA_GOT_IP, on_wifi_event, NULL));
    ESP_ERROR_CHECK(esp_wifi_set_mode(WIFI_MODE_STA));
    ESP_ERROR_CHECK(esp_wifi_start());

    BaseType_t ok = xTaskCreatePinnedToCore(wifi_link_task, "p4_wifi_link", 10240, NULL, 6, NULL, 0);
    if (ok != pdPASS) return ESP_ERR_NO_MEM;

    return ESP_OK;
}

void p4_net_link_on_usb_welcome(deck_link_t *usb_link, const char *device_name, bool approved)
{
    if (!usb_link || !approved) return;
    xSemaphoreTake(s_lock, portMAX_DELAY);
    const char *want_serial = deck_link_cert_serial(usb_link);
    if (deck_cert_needed(&s_cert, want_serial) && s_pairing.seq == 0) {
        const char *cn = (device_name && device_name[0]) ? device_name : s_base_cfg.board_id;
        uint32_t seq = deck_pair_request(usb_link, &s_pairing, cn);
        ESP_LOGI(TAG, "Requested TLS pairing cert (cn=%s seq=%u)", cn ? cn : "", (unsigned)seq);
    }
    s_usb_status_dirty = true;
    xSemaphoreGive(s_lock);
}

void p4_net_link_on_cert_issued(deck_link_t *usb_link, uint32_t seq, const agentsdeck_link_v1_CertIssued *cert)
{
    (void)usb_link;
    if (!cert) return;
    xSemaphoreTake(s_lock, portMAX_DELAY);
    if (deck_pair_accept(&s_pairing, seq, cert, &s_cert)) {
        if (s_kv_ok) {
            (void)deck_store_save_cert(&s_kv, &s_cert);
        }
        ESP_LOGI(TAG, "Paired TLS cert saved (serial=%s hosts=%u port=%u)",
                 s_cert.cert_serial, (unsigned)s_cert.host_count, (unsigned)s_cert.port);
    }
    s_usb_status_dirty = true;
    xSemaphoreGive(s_lock);
}

uint32_t p4_net_link_on_wifi_config(deck_link_t *usb_link, const char *ssid, const char *password, bool forget)
{
    (void)usb_link;
    xSemaphoreTake(s_lock, portMAX_DELAY);
    if (forget || !ssid || !ssid[0]) {
        memset(&s_wifi, 0, sizeof(s_wifi));
        s_wifi_connect_requested = false;
        s_has_ip = false;
        s_ip_str[0] = '\0';
        s_rssi = 0;
        s_wifi_state = agentsdeck_link_v1_WifiState_WIFI_NOT_SET;
        s_usb_status_dirty = true;
        if (s_kv_ok) (void)deck_store_clear_wifi(&s_kv);
        esp_wifi_disconnect();
    } else {
        snprintf(s_wifi.ssid, sizeof(s_wifi.ssid), "%s", ssid);
        snprintf(s_wifi.password, sizeof(s_wifi.password), "%s", password ? password : "");
        s_has_ip = false;
        s_ip_str[0] = '\0';
        s_rssi = 0;
        s_wifi_state = agentsdeck_link_v1_WifiState_WIFI_JOINING;
        s_usb_status_dirty = true;
        if (s_kv_ok && !deck_store_save_wifi(&s_kv, &s_wifi)) {
            xSemaphoreGive(s_lock);
            return 500;
        }
        apply_wifi_creds_locked();
    }
    xSemaphoreGive(s_lock);
    return 204;
}

void p4_net_link_poll_usb(deck_link_t *usb_link)
{
    if (!usb_link || !deck_link_online(usb_link) || !s_usb_status_dirty) return;
    s_usb_status_dirty = false;
    agentsdeck_link_v1_NetStatus ns;
    xSemaphoreTake(s_lock, portMAX_DELAY);
    fill_net_status_locked(&ns, agentsdeck_link_v1_Transport_TRANSPORT_SERIAL);
    xSemaphoreGive(s_lock);
    (void)deck_net_status(usb_link, &ns);
}

bool p4_net_link_wifi_online(void)
{
    return s_wifi_link_active && deck_link_online(&s_wifi_link);
}

uint32_t p4_net_link_answer(const char *agent_id, const char *prompt_id, const char *key)
{
    if (!p4_net_link_wifi_online() || !s_wifi_actions) return 0;
    wifi_act_t wa = {.kind = 1};
    snprintf(wa.agent_id, sizeof(wa.agent_id), "%s", agent_id ? agent_id : "");
    snprintf(wa.prompt_id, sizeof(wa.prompt_id), "%s", prompt_id ? prompt_id : "");
    snprintf(wa.key, sizeof(wa.key), "%s", key ? key : "");
    return xQueueSend(s_wifi_actions, &wa, 0) == pdTRUE ? 1 : 0;
}

uint32_t p4_net_link_focus(const char *agent_id)
{
    if (!p4_net_link_wifi_online() || !s_wifi_actions) return 0;
    wifi_act_t wa = {.kind = 2};
    snprintf(wa.agent_id, sizeof(wa.agent_id), "%s", agent_id ? agent_id : "");
    return xQueueSend(s_wifi_actions, &wa, 0) == pdTRUE ? 1 : 0;
}

uint32_t p4_net_link_interrupt(const char *agent_id)
{
    if (!p4_net_link_wifi_online() || !s_wifi_actions) return 0;
    wifi_act_t wa = {.kind = 3};
    snprintf(wa.agent_id, sizeof(wa.agent_id), "%s", agent_id ? agent_id : "");
    return xQueueSend(s_wifi_actions, &wa, 0) == pdTRUE ? 1 : 0;
}
