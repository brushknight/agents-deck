#include "link_task.h"

#include <stdio.h>
#include <string.h>

#include "agents.h"
#include "deck_link.h"
#include "display_init_jc8012p4a1.h"
#include "esp_log.h"
#include "esp_mac.h"
#include "freertos/FreeRTOS.h"
#include "freertos/queue.h"
#include "freertos/task.h"
#include "p4_net_link.h"
#include "usb_cdc_link.h"

static const char *TAG = "link_task";

static deck_link_t s_link;
static QueueHandle_t s_actions;
static uint32_t s_pending_seq;
// deck_link_init() keeps pointers to config strings; s_board_id must outlive link_task_start().
static char s_board_id[24];

static uint32_t millis_now(void *user)
{
    (void)user;
    return agents_now_ms();
}

static void set_link_status(link_status_t st)
{
    agents_t *s = agents_lock();
    if (s->link != st) {
        s->link = st;
        s->version++;
    }
    agents_unlock();
}

static void on_welcome(deck_link_t *l, const char *name, agentsdeck_link_v1_Scope scope, bool approved)
{
    (void)l;
    agents_t *s = agents_lock();
    snprintf(s->device_name, sizeof(s->device_name), "%s", name ? name : "");
    s->scope = scope;
    s->link = approved ? LINK_ONLINE : LINK_NOT_APPROVED;
    s->version++;
    agents_unlock();

    const char *scope_s = (scope == agentsdeck_link_v1_Scope_SCOPE_ADMIN) ? "admin"
                        : (scope == agentsdeck_link_v1_Scope_SCOPE_ACT) ? "act" : "view";
    ESP_LOGI(TAG, "Welcome: name='%s' scope=%s approved=%s", name ? name : "", scope_s, approved ? "yes" : "no");
    if (l == &s_link) {
        p4_net_link_on_usb_welcome(l, name, approved);
    }
}

static void on_cert_issued(deck_link_t *l, uint32_t seq, const agentsdeck_link_v1_CertIssued *cert)
{
    p4_net_link_on_cert_issued(l, seq, cert);
}

static uint32_t on_wifi_config(deck_link_t *l, const char *ssid, const char *password, bool forget)
{
    return p4_net_link_on_wifi_config(l, ssid, password, forget);
}

static bool usb_is_online(void)
{
    return deck_link_online(&s_link);
}

static void on_snapshot_begin(deck_link_t *l, const agentsdeck_link_v1_Server *server, uint32_t agent_count)
{
    (void)l;
    (void)agent_count;
    agents_t *s = agents_lock();
    if (server && server->time_ms) {
        s->clock_offset_ms = (int64_t)server->time_ms - (int64_t)agents_now_ms();
    }
    agents_snapshot_begin(s);
    agents_unlock();
}

static void on_agent(deck_link_t *l, const agentsdeck_link_v1_Agent *a)
{
    (void)l;
    agents_t *s = agents_lock();
    agents_put(s, a);
    agents_unlock();
}

static void on_agent_removed(deck_link_t *l, const char *id)
{
    (void)l;
    agents_t *s = agents_lock();
    agents_remove(s, id);
    agents_unlock();
}

static void on_snapshot_end(deck_link_t *l)
{
    (void)l;
    agents_t *s = agents_lock();
    agents_snapshot_end(s);
    agents_unlock();
}

static void on_online(deck_link_t *l)
{
    set_link_status(deck_link_approved(l) ? LINK_ONLINE : LINK_NOT_APPROVED);
}

static void on_offline(deck_link_t *l)
{
    (void)l;
    set_link_status(LINK_OFFLINE);
}

static void on_ping(deck_link_t *l, uint32_t seq, uint64_t time_ms)
{
    (void)l;
    (void)seq;
    if (time_ms) {
        agents_t *s = agents_lock();
        s->clock_offset_ms = (int64_t)time_ms - (int64_t)agents_now_ms();
        agents_unlock();
    }
}

static void on_result(deck_link_t *l, uint32_t seq, uint32_t code, const char *error)
{
    (void)l;
    if (seq != s_pending_seq) return;
    s_pending_seq = 0;

    char msg[96];
    agents_t *s = agents_lock();
    switch (code) {
    case 200:
    case 204:
        snprintf(msg, sizeof(msg), "Done");
        break;
    case 403:
        snprintf(msg, sizeof(msg), "Read-only: run agentctl devices scope %s act", s->device_name);
        break;
    case 409:
        snprintf(msg, sizeof(msg), "Prompt changed");
        break;
    default:
        snprintf(msg, sizeof(msg), "%s", (error && error[0]) ? error : "Action failed");
        break;
    }
    agents_say(s, msg, code == 403 ? 8000 : 3500);
    agents_unlock();
}

static void run_action(const link_action_t *a)
{
    bool use_usb = deck_link_online(&s_link);
    switch (a->kind) {
    case LINK_ACTION_ANSWER:
        s_pending_seq = use_usb ? deck_answer(&s_link, a->agent_id, a->prompt_id, a->key)
                                : p4_net_link_answer(a->agent_id, a->prompt_id, a->key);
        break;
    case LINK_ACTION_FOCUS:
        s_pending_seq = use_usb ? deck_focus(&s_link, a->agent_id)
                                : p4_net_link_focus(a->agent_id);
        break;
    case LINK_ACTION_INTERRUPT:
        s_pending_seq = use_usb ? deck_interrupt(&s_link, a->agent_id)
                                : p4_net_link_interrupt(a->agent_id);
        break;
    }
}

static void link_task(void *arg)
{
    (void)arg;
    uint8_t buf[512];
    deck_link_begin(&s_link);
    for (;;) {
        int n = usb_cdc_link_read(buf, sizeof(buf), 10);
        if (n > 0) {
            deck_link_feed(&s_link, buf, (size_t)n);
        }
        link_action_t act;
        while (xQueueReceive(s_actions, &act, 0) == pdTRUE) {
            run_action(&act);
        }
        deck_link_poll(&s_link);
        p4_net_link_poll_usb(&s_link);
    }
}

static void make_board_id(char *out, size_t out_len)
{
    uint8_t mac[6] = {0};
    if (esp_read_mac(mac, ESP_MAC_EFUSE_FACTORY) != ESP_OK || mac[0] == 0) {
        memset(mac, 0, sizeof(mac));
        (void)esp_read_mac(mac, ESP_MAC_BASE);
    }
    snprintf(out, out_len, "%02X:%02X:%02X:%02X:%02X:%02X", mac[0], mac[1], mac[2], mac[3], mac[4], mac[5]);
}

esp_err_t link_task_start(void)
{
    agents_init();
    s_actions = xQueueCreate(8, sizeof(link_action_t));
    if (!s_actions) return ESP_ERR_NO_MEM;

    make_board_id(s_board_id, sizeof(s_board_id));

    deck_link_config_t cfg = {0};
    cfg.write = usb_cdc_link_write;
    cfg.millis = millis_now;
    cfg.user = NULL;
    cfg.board_id = s_board_id;
    cfg.type = "guition-jc8012p4a1";
    cfg.firmware = "0.1.0";
    cfg.display_width = JC8012_LANDSCAPE_W;
    cfg.display_height = JC8012_LANDSCAPE_H;
    cfg.display_color = true;
    cfg.inputs[0] = agentsdeck_link_v1_Input_INPUT_TOUCH;
    cfg.input_count = 1;
    cfg.first_slot = 1;
    cfg.slot_count = 16;
    cfg.fields = agentsdeck_link_v1_FieldGroup_FIELDS_TILE |
                 agentsdeck_link_v1_FieldGroup_FIELDS_CARD |
                 agentsdeck_link_v1_FieldGroup_FIELDS_PROMPT |
                 agentsdeck_link_v1_FieldGroup_FIELDS_NUMBERS;
    cfg.on_welcome = on_welcome;
    cfg.on_agent = on_agent;
    cfg.on_agent_removed = on_agent_removed;
    cfg.on_snapshot_begin = on_snapshot_begin;
    cfg.on_snapshot_end = on_snapshot_end;
    cfg.on_result = on_result;
    cfg.on_online = on_online;
    cfg.on_offline = on_offline;
    cfg.on_ping = on_ping;
    cfg.on_cert_issued = on_cert_issued;
    cfg.on_wifi_config = on_wifi_config;

    deck_link_init(&s_link, &cfg);
    (void)p4_net_link_init(&cfg, usb_is_online);

    esp_err_t err = usb_cdc_link_init();
    if (err != ESP_OK) return err;

    BaseType_t ok = xTaskCreatePinnedToCore(link_task, "deck_link", 12288, NULL, 8, NULL, 0);
    if (ok != pdPASS) return ESP_ERR_NO_MEM;

    ESP_LOGI(TAG, "Deck Link started. board_id=%s type=guition-jc8012p4a1 slots=1..16", s_board_id);
    return ESP_OK;
}

bool link_send(const link_action_t *action)
{
    if (!s_actions || !action) return false;
    return xQueueSend(s_actions, action, 0) == pdTRUE;
}
