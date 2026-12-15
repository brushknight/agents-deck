#include "ui_deck.h"

#include <inttypes.h>
#include <stdio.h>
#include <string.h>

#include "agents.h"
#include "display_init_jc8012p4a1.h"
#include "esp_heap_caps.h"
#include "esp_log.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"
#include "link_task.h"
#include "lvgl.h"
#include "touch_init_jc8012p4a1.h"

static const char *TAG = "ui_deck";

// Deck palette (matches backend/internal/web/static/settings.css and t4s3-panel).
#define C_BG      0x0A0A0A
#define C_PANEL   0x141412
#define C_EMPTY   0x0B0B0B
#define C_LINE    0x262622
#define C_FOCUSED 0x24241F
#define C_INK     0xE8E4DC
#define C_DIM     0x7A776F
#define C_ACCENT  0xFF4D00
#define C_GREEN   0x30A46C
#define C_RED     0xE5484D
#define C_AMBER   0xD9A520
#define C_BLUE    0x3B82F6

#define HEADER_H 64
#define GAP      12
#define COLS     4
#define ROWS     4
#define SLOTS    (COLS * ROWS)
#define TILE_W   ((JC8012_LANDSCAPE_W - GAP * (COLS + 1)) / COLS)
#define TILE_H   ((JC8012_LANDSCAPE_H - HEADER_H - GAP * (ROWS + 1)) / ROWS)

typedef struct {
    lv_obj_t *box;
    lv_obj_t *stripe;
    lv_obj_t *slot_lbl;
    lv_obj_t *badge;
    lv_obj_t *title;
    lv_obj_t *meta;
    lv_obj_t *bar;
    char id[12];
} tile_ui_t;

static lv_obj_t *s_grid_scr = NULL;
static lv_obj_t *s_card_scr = NULL;
static lv_obj_t *s_head_status = NULL;
static lv_obj_t *s_head_counts = NULL;
static lv_obj_t *s_head_dot = NULL;
static lv_obj_t *s_toast = NULL;
static lv_obj_t *s_toast_lbl = NULL;

static tile_ui_t s_tiles[SLOTS];

// Card screen widgets
static lv_obj_t *s_card_title = NULL;
static lv_obj_t *s_card_sub = NULL;
static lv_obj_t *s_card_status = NULL;
static lv_obj_t *s_card_ctx = NULL;
static lv_obj_t *s_card_detail = NULL;
static lv_obj_t *s_card_opts_row = NULL;
static lv_obj_t *s_card_opt_btns[6] = {NULL};
static lv_obj_t *s_card_opt_lbls[6] = {NULL};
static lv_obj_t *s_card_interrupt_btn = NULL;

static char s_open_id[12] = "";
static char s_open_prompt_id[16] = "";
static char s_open_opt_keys[6][8];
static uint32_t s_seen_version = UINT32_MAX;
static uint32_t s_last_age_refresh_ms = 0;

static void read_touch_cb(lv_indev_t *indev, lv_indev_data_t *data)
{
    (void)indev;
    int x = 0, y = 0;
    if (touch_jc_read(&x, &y)) {
        data->point.x = x;
        data->point.y = y;
        data->state = LV_INDEV_STATE_PRESSED;
    } else {
        data->state = LV_INDEV_STATE_RELEASED;
    }
}

static void format_age(int64_t age_ms, char *out, size_t cap)
{
    if (age_ms < 0) age_ms = 0;
    int64_t s = age_ms / 1000;
    if (s < 60) {
        snprintf(out, cap, "%llds", (long long)s);
    } else if (s < 3600) {
        snprintf(out, cap, "%lldm", (long long)(s / 60));
    } else {
        snprintf(out, cap, "%lldh", (long long)(s / 3600));
    }
}

static uint32_t status_color(const agentsdeck_link_v1_Agent *a)
{
    switch (a->status) {
    case agentsdeck_link_v1_Status_STATUS_WAITING:  return C_ACCENT;
    case agentsdeck_link_v1_Status_STATUS_ERROR:    return C_RED;
    case agentsdeck_link_v1_Status_STATUS_RUNNING:  return C_GREEN;
    case agentsdeck_link_v1_Status_STATUS_STARTING: return C_BLUE;
    case agentsdeck_link_v1_Status_STATUS_IDLE:     return a->unseen ? C_AMBER : C_DIM;
    default:                                        return C_DIM;
    }
}

static const char *status_word(const agentsdeck_link_v1_Agent *a)
{
    switch (a->status) {
    case agentsdeck_link_v1_Status_STATUS_WAITING:  return "NEEDS YOU";
    case agentsdeck_link_v1_Status_STATUS_ERROR:    return "ERROR";
    case agentsdeck_link_v1_Status_STATUS_RUNNING:  return "RUNNING";
    case agentsdeck_link_v1_Status_STATUS_STARTING: return "STARTING";
    case agentsdeck_link_v1_Status_STATUS_EXITED:   return "EXITED";
    case agentsdeck_link_v1_Status_STATUS_IDLE:     return a->unseen ? "HUNGRY" : "IDLE";
    default:                                        return "UNKNOWN";
    }
}

static void build_activity_line(const agentsdeck_link_v1_Agent *a, char *out, size_t cap)
{
    out[0] = '\0';
    switch (a->status) {
    case agentsdeck_link_v1_Status_STATUS_RUNNING:
        if (!a->has_activity || !a->activity.tool[0]) {
            snprintf(out, cap, "thinking");
        } else if (a->activity.detail[0]) {
            snprintf(out, cap, "%s %s", a->activity.tool, a->activity.detail);
        } else {
            snprintf(out, cap, "%s", a->activity.tool);
        }
        break;
    case agentsdeck_link_v1_Status_STATUS_WAITING:
        if (a->has_waiting && a->waiting.title[0]) {
            snprintf(out, cap, "%s", a->waiting.title);
        } else {
            snprintf(out, cap, "needs input");
        }
        break;
    case agentsdeck_link_v1_Status_STATUS_ERROR:
        snprintf(out, cap, "%s", a->error[0] ? a->error : "error");
        break;
    case agentsdeck_link_v1_Status_STATUS_IDLE:
        if (a->last_prompt[0]) {
            snprintf(out, cap, "%s", a->last_prompt);
        } else if (a->folder[0]) {
            snprintf(out, cap, "%s", a->folder);
        }
        break;
    default:
        if (a->folder[0]) {
            snprintf(out, cap, "%s", a->folder);
        }
        break;
    }
}

static int context_pct(const agentsdeck_link_v1_Agent *a)
{
    if (!a->has_context || a->context.window <= 0) return 0;
    int64_t pct = (a->context.used * 100 + a->context.window / 2) / a->context.window;
    if (pct < 0) pct = 0;
    if (pct > 100) pct = 100;
    return (int)pct;
}

static void on_tile_clicked(lv_event_t *e)
{
    int idx = (int)(intptr_t)lv_event_get_user_data(e);
    if (idx < 0 || idx >= SLOTS || !s_tiles[idx].id[0]) return;

    snprintf(s_open_id, sizeof(s_open_id), "%s", s_tiles[idx].id);
    s_seen_version = UINT32_MAX; // force immediate card render
    lv_screen_load(s_card_scr);
}

static void on_card_back(lv_event_t *e)
{
    (void)e;
    s_open_id[0] = '\0';
    s_seen_version = UINT32_MAX;
    lv_screen_load(s_grid_scr);
}

static void on_card_focus(lv_event_t *e)
{
    (void)e;
    if (!s_open_id[0]) return;
    link_action_t act = {.kind = LINK_ACTION_FOCUS};
    snprintf(act.agent_id, sizeof(act.agent_id), "%s", s_open_id);
    link_send(&act);
}

static void on_card_interrupt(lv_event_t *e)
{
    (void)e;
    if (!s_open_id[0]) return;
    link_action_t act = {.kind = LINK_ACTION_INTERRUPT};
    snprintf(act.agent_id, sizeof(act.agent_id), "%s", s_open_id);
    link_send(&act);
}

static void on_card_option(lv_event_t *e)
{
    int opt_idx = (int)(intptr_t)lv_event_get_user_data(e);
    if (!s_open_id[0] || opt_idx < 0 || opt_idx >= 6) return;

    link_action_t act = {.kind = LINK_ACTION_ANSWER};
    snprintf(act.agent_id, sizeof(act.agent_id), "%s", s_open_id);
    snprintf(act.prompt_id, sizeof(act.prompt_id), "%s", s_open_prompt_id);
    snprintf(act.key, sizeof(act.key), "%s", s_open_opt_keys[opt_idx]);
    link_send(&act);
}

static lv_obj_t *make_btn(lv_obj_t *parent, const char *text, uint32_t bg_hex, lv_event_cb_t cb, void *user)
{
    lv_obj_t *btn = lv_button_create(parent);
    lv_obj_set_style_bg_color(btn, lv_color_hex(bg_hex), 0);
    lv_obj_set_style_border_color(btn, lv_color_hex(C_LINE), 0);
    lv_obj_set_style_border_width(btn, 1, 0);
    lv_obj_set_style_radius(btn, 8, 0);
    lv_obj_set_style_pad_hor(btn, 20, 0);
    lv_obj_set_style_pad_ver(btn, 12, 0);
    lv_obj_add_event_cb(btn, cb, LV_EVENT_CLICKED, user);

    lv_obj_t *lbl = lv_label_create(btn);
    lv_label_set_text(lbl, text);
    lv_obj_set_style_text_color(lbl, lv_color_hex(C_INK), 0);
    lv_obj_set_style_text_font(lbl, &lv_font_montserrat_20, 0);
    lv_obj_center(lbl);
    return btn;
}

static void build_grid_screen(void)
{
    s_grid_scr = lv_obj_create(NULL);
    lv_obj_set_style_bg_color(s_grid_scr, lv_color_hex(C_BG), 0);
    lv_obj_set_style_pad_all(s_grid_scr, 0, 0);
    lv_obj_set_scrollable(s_grid_scr, false);

    // Header
    lv_obj_t *head = lv_obj_create(s_grid_scr);
    lv_obj_set_size(head, JC8012_LANDSCAPE_W, HEADER_H);
    lv_obj_set_pos(head, 0, 0);
    lv_obj_set_style_bg_color(head, lv_color_hex(C_PANEL), 0);
    lv_obj_set_style_border_color(head, lv_color_hex(C_LINE), 0);
    lv_obj_set_style_border_width(head, 1, 0);
    lv_obj_set_style_border_side(head, LV_BORDER_SIDE_BOTTOM, 0);
    lv_obj_set_style_radius(head, 0, 0);
    lv_obj_set_scrollable(head, false);

    s_head_dot = lv_obj_create(head);
    lv_obj_set_size(s_head_dot, 14, 14);
    lv_obj_set_pos(s_head_dot, 20, (HEADER_H - 14) / 2);
    lv_obj_set_style_radius(s_head_dot, LV_RADIUS_CIRCLE, 0);
    lv_obj_set_style_border_width(s_head_dot, 0, 0);
    lv_obj_set_style_bg_color(s_head_dot, lv_color_hex(C_AMBER), 0);

    lv_obj_t *brand = lv_label_create(head);
    lv_label_set_text(brand, "AGENTS DECK");
    lv_obj_set_style_text_color(brand, lv_color_hex(C_INK), 0);
    lv_obj_set_style_text_font(brand, &lv_font_montserrat_24, 0);
    lv_obj_set_pos(brand, 44, 18);

    s_head_status = lv_label_create(head);
    lv_label_set_text(s_head_status, "waiting for agentctl");
    lv_obj_set_style_text_color(s_head_status, lv_color_hex(C_DIM), 0);
    lv_obj_set_style_text_font(s_head_status, &lv_font_montserrat_16, 0);
    lv_obj_set_pos(s_head_status, 240, 22);

    s_head_counts = lv_label_create(head);
    lv_label_set_text(s_head_counts, "");
    lv_obj_set_style_text_color(s_head_counts, lv_color_hex(C_INK), 0);
    lv_obj_set_style_text_font(s_head_counts, &lv_font_montserrat_20, 0);
    lv_obj_align(s_head_counts, LV_ALIGN_RIGHT_MID, -20, 0);

    // 4x4 Grid
    for (int i = 0; i < SLOTS; i++) {
        int col = i % COLS;
        int row = i / COLS;
        int x = GAP + col * (TILE_W + GAP);
        int y = HEADER_H + GAP + row * (TILE_H + GAP);

        tile_ui_t *t = &s_tiles[i];
        t->box = lv_obj_create(s_grid_scr);
        lv_obj_set_pos(t->box, x, y);
        lv_obj_set_size(t->box, TILE_W, TILE_H);
        lv_obj_set_style_bg_color(t->box, lv_color_hex(C_EMPTY), 0);
        lv_obj_set_style_border_color(t->box, lv_color_hex(C_LINE), 0);
        lv_obj_set_style_border_width(t->box, 1, 0);
        lv_obj_set_style_radius(t->box, 10, 0);
        lv_obj_set_style_pad_all(t->box, 12, 0);
        lv_obj_set_scrollable(t->box, false);
        lv_obj_set_clickable(t->box, true);
        lv_obj_add_event_cb(t->box, on_tile_clicked, LV_EVENT_CLICKED, (void *)(intptr_t)i);

        t->stripe = lv_obj_create(t->box);
        lv_obj_set_size(t->stripe, TILE_W - 26, 4);
        lv_obj_align(t->stripe, LV_ALIGN_TOP_MID, 0, -4);
        lv_obj_set_style_radius(t->stripe, 2, 0);
        lv_obj_set_style_border_width(t->stripe, 0, 0);
        lv_obj_set_style_bg_color(t->stripe, lv_color_hex(C_LINE), 0);

        t->slot_lbl = lv_label_create(t->box);
        char sbuf[8];
        snprintf(sbuf, sizeof(sbuf), "%d", i + 1);
        lv_label_set_text(t->slot_lbl, sbuf);
        lv_obj_set_style_text_color(t->slot_lbl, lv_color_hex(C_DIM), 0);
        lv_obj_set_style_text_font(t->slot_lbl, &lv_font_montserrat_16, 0);
        lv_obj_align(t->slot_lbl, LV_ALIGN_TOP_LEFT, 0, 6);

        t->badge = lv_label_create(t->box);
        lv_label_set_text(t->badge, "");
        lv_obj_set_style_text_color(t->badge, lv_color_hex(C_DIM), 0);
        lv_obj_set_style_text_font(t->badge, &lv_font_montserrat_16, 0);
        lv_obj_align(t->badge, LV_ALIGN_TOP_RIGHT, 0, 6);

        t->title = lv_label_create(t->box);
        lv_label_set_text(t->title, "");
        lv_label_set_long_mode(t->title, LV_LABEL_LONG_DOT);
        lv_obj_set_width(t->title, TILE_W - 26);
        lv_obj_set_style_text_color(t->title, lv_color_hex(C_INK), 0);
        lv_obj_set_style_text_font(t->title, &lv_font_montserrat_24, 0);
        lv_obj_align(t->title, LV_ALIGN_TOP_LEFT, 0, 36);

        t->meta = lv_label_create(t->box);
        lv_label_set_text(t->meta, "");
        lv_label_set_long_mode(t->meta, LV_LABEL_LONG_DOT);
        lv_obj_set_width(t->meta, TILE_W - 26);
        lv_obj_set_style_text_color(t->meta, lv_color_hex(C_DIM), 0);
        lv_obj_set_style_text_font(t->meta, &lv_font_montserrat_16, 0);
        lv_obj_align(t->meta, LV_ALIGN_TOP_LEFT, 0, 74);

        t->bar = lv_bar_create(t->box);
        lv_obj_set_size(t->bar, TILE_W - 26, 6);
        lv_obj_align(t->bar, LV_ALIGN_BOTTOM_MID, 0, 0);
        lv_bar_set_range(t->bar, 0, 100);
        lv_bar_set_value(t->bar, 0, LV_ANIM_OFF);
        lv_obj_set_style_bg_color(t->bar, lv_color_hex(C_LINE), LV_PART_MAIN);
        lv_obj_set_style_bg_color(t->bar, lv_color_hex(C_DIM), LV_PART_INDICATOR);
        lv_obj_set_hidden(t->bar, true);
    }

    // Toast overlay
    s_toast = lv_obj_create(lv_layer_top());
    lv_obj_set_size(s_toast, LV_SIZE_CONTENT, LV_SIZE_CONTENT);
    lv_obj_align(s_toast, LV_ALIGN_BOTTOM_MID, 0, -24);
    lv_obj_set_style_bg_color(s_toast, lv_color_hex(C_PANEL), 0);
    lv_obj_set_style_border_color(s_toast, lv_color_hex(C_ACCENT), 0);
    lv_obj_set_style_border_width(s_toast, 2, 0);
    lv_obj_set_style_radius(s_toast, 10, 0);
    lv_obj_set_style_pad_hor(s_toast, 24, 0);
    lv_obj_set_style_pad_ver(s_toast, 12, 0);
    lv_obj_set_hidden(s_toast, true);

    s_toast_lbl = lv_label_create(s_toast);
    lv_obj_set_style_text_color(s_toast_lbl, lv_color_hex(C_INK), 0);
    lv_obj_set_style_text_font(s_toast_lbl, &lv_font_montserrat_20, 0);
}

static void build_card_screen(void)
{
    s_card_scr = lv_obj_create(NULL);
    lv_obj_set_style_bg_color(s_card_scr, lv_color_hex(C_BG), 0);
    lv_obj_set_style_pad_all(s_card_scr, 24, 0);
    lv_obj_set_scrollable(s_card_scr, false);

    lv_obj_t *top = lv_obj_create(s_card_scr);
    lv_obj_set_size(top, JC8012_LANDSCAPE_W - 48, 72);
    lv_obj_set_pos(top, 0, 0);
    lv_obj_set_style_bg_opa(top, LV_OPA_TRANSP, 0);
    lv_obj_set_style_border_width(top, 0, 0);
    lv_obj_set_style_pad_all(top, 0, 0);
    lv_obj_set_scrollable(top, false);

    make_btn(top, "< Grid", C_PANEL, on_card_back, NULL);

    lv_obj_t *focus_btn = make_btn(top, "Focus", C_PANEL, on_card_focus, NULL);
    lv_obj_align(focus_btn, LV_ALIGN_RIGHT_MID, -160, 0);

    s_card_interrupt_btn = make_btn(top, "Interrupt", C_RED, on_card_interrupt, NULL);
    lv_obj_align(s_card_interrupt_btn, LV_ALIGN_RIGHT_MID, 0, 0);

    s_card_title = lv_label_create(s_card_scr);
    lv_obj_set_pos(s_card_title, 0, 92);
    lv_obj_set_width(s_card_title, JC8012_LANDSCAPE_W - 48);
    lv_obj_set_style_text_color(s_card_title, lv_color_hex(C_INK), 0);
    lv_obj_set_style_text_font(s_card_title, &lv_font_montserrat_36, 0);

    s_card_sub = lv_label_create(s_card_scr);
    lv_obj_set_pos(s_card_sub, 0, 142);
    lv_obj_set_style_text_color(s_card_sub, lv_color_hex(C_DIM), 0);
    lv_obj_set_style_text_font(s_card_sub, &lv_font_montserrat_20, 0);

    s_card_status = lv_label_create(s_card_scr);
    lv_obj_set_pos(s_card_status, 0, 184);
    lv_obj_set_style_text_color(s_card_status, lv_color_hex(C_ACCENT), 0);
    lv_obj_set_style_text_font(s_card_status, &lv_font_montserrat_24, 0);

    s_card_ctx = lv_label_create(s_card_scr);
    lv_obj_set_pos(s_card_ctx, 0, 224);
    lv_obj_set_style_text_color(s_card_ctx, lv_color_hex(C_DIM), 0);
    lv_obj_set_style_text_font(s_card_ctx, &lv_font_montserrat_20, 0);

    lv_obj_t *detail_box = lv_obj_create(s_card_scr);
    lv_obj_set_pos(detail_box, 0, 272);
    lv_obj_set_size(detail_box, JC8012_LANDSCAPE_W - 48, 340);
    lv_obj_set_style_bg_color(detail_box, lv_color_hex(C_PANEL), 0);
    lv_obj_set_style_border_color(detail_box, lv_color_hex(C_LINE), 0);
    lv_obj_set_style_border_width(detail_box, 1, 0);
    lv_obj_set_style_radius(detail_box, 12, 0);
    lv_obj_set_style_pad_all(detail_box, 20, 0);

    s_card_detail = lv_label_create(detail_box);
    lv_obj_set_width(s_card_detail, JC8012_LANDSCAPE_W - 92);
    lv_label_set_long_mode(s_card_detail, LV_LABEL_LONG_WRAP);
    lv_obj_set_style_text_color(s_card_detail, lv_color_hex(C_INK), 0);
    lv_obj_set_style_text_font(s_card_detail, &lv_font_montserrat_20, 0);

    s_card_opts_row = lv_obj_create(s_card_scr);
    lv_obj_set_pos(s_card_opts_row, 0, 632);
    lv_obj_set_size(s_card_opts_row, JC8012_LANDSCAPE_W - 48, 96);
    lv_obj_set_style_bg_opa(s_card_opts_row, LV_OPA_TRANSP, 0);
    lv_obj_set_style_border_width(s_card_opts_row, 0, 0);
    lv_obj_set_style_pad_all(s_card_opts_row, 0, 0);
    lv_obj_set_flex_flow(s_card_opts_row, LV_FLEX_FLOW_ROW);
    lv_obj_set_style_pad_column(s_card_opts_row, 16, 0);

    for (int i = 0; i < 6; i++) {
        lv_obj_t *btn = lv_button_create(s_card_opts_row);
        lv_obj_set_style_bg_color(btn, lv_color_hex(C_ACCENT), 0);
        lv_obj_set_style_radius(btn, 10, 0);
        lv_obj_set_style_pad_hor(btn, 24, 0);
        lv_obj_set_style_pad_ver(btn, 16, 0);
        lv_obj_add_event_cb(btn, on_card_option, LV_EVENT_CLICKED, (void *)(intptr_t)i);
        lv_obj_set_hidden(btn, true);

        lv_obj_t *lbl = lv_label_create(btn);
        lv_obj_set_style_text_color(lbl, lv_color_hex(C_INK), 0);
        lv_obj_set_style_text_font(lbl, &lv_font_montserrat_20, 0);
        lv_obj_center(lbl);

        s_card_opt_btns[i] = btn;
        s_card_opt_lbls[i] = lbl;
    }
}

static void refresh_ui(void)
{
    uint32_t now = agents_now_ms();
    agents_t *s = agents_lock();

    bool age_tick = (now - s_last_age_refresh_ms) >= 1000;
    if (s->version == s_seen_version && !age_tick) {
        agents_unlock();
        return;
    }
    s_seen_version = s->version;
    s_last_age_refresh_ms = now;
    int64_t now_epoch_ms = (int64_t)now + s->clock_offset_ms;

    // Toast
    if (s->message[0] && (int32_t)(s->message_until_ms - now) > 0) {
        lv_label_set_text(s_toast_lbl, s->message);
        lv_obj_set_hidden(s_toast, false);
    } else {
        lv_obj_set_hidden(s_toast, true);
    }

    // Header
    switch (s->link) {
    case LINK_ONLINE:
        lv_obj_set_style_bg_color(s_head_dot, lv_color_hex(C_GREEN), 0);
        lv_label_set_text(s_head_status, s->device_name[0] ? s->device_name : "online");
        break;
    case LINK_NOT_APPROVED:
        lv_obj_set_style_bg_color(s_head_dot, lv_color_hex(C_ACCENT), 0);
        lv_label_set_text_fmt(s_head_status, "approve: agentctl devices approve %s",
                              s->device_name[0] ? s->device_name : "<board>");
        break;
    case LINK_OFFLINE:
        lv_obj_set_style_bg_color(s_head_dot, lv_color_hex(C_RED), 0);
        lv_label_set_text(s_head_status, "offline");
        break;
    default:
        lv_obj_set_style_bg_color(s_head_dot, lv_color_hex(C_AMBER), 0);
        lv_label_set_text(s_head_status, "waiting for agentctl");
        break;
    }

    int running = 0, waiting = 0, err_cnt = 0;
    for (int i = 0; i < s->count; i++) {
        switch (s->agents[i]->status) {
        case agentsdeck_link_v1_Status_STATUS_RUNNING: running++; break;
        case agentsdeck_link_v1_Status_STATUS_WAITING: waiting++; break;
        case agentsdeck_link_v1_Status_STATUS_ERROR:   err_cnt++; break;
        default: break;
        }
    }
    lv_label_set_text_fmt(s_head_counts, "%d running  |  %d needs you  |  %d err", running, waiting, err_cnt);

    // 4x4 Grid tiles (slots 1..16)
    for (int i = 0; i < SLOTS; i++) {
        tile_ui_t *t = &s_tiles[i];
        const agentsdeck_link_v1_Agent *a = agents_find_slot(s, (uint32_t)(i + 1));
        if (!a) {
            t->id[0] = '\0';
            lv_obj_set_style_bg_color(t->box, lv_color_hex(C_EMPTY), 0);
            lv_obj_set_style_border_color(t->box, lv_color_hex(C_LINE), 0);
            lv_obj_set_style_bg_color(t->stripe, lv_color_hex(C_LINE), 0);
            lv_label_set_text(t->badge, "");
            lv_label_set_text(t->title, "");
            lv_label_set_text(t->meta, "");
            lv_obj_set_hidden(t->bar, true);
            continue;
        }

        snprintf(t->id, sizeof(t->id), "%s", a->id);
        uint32_t col = status_color(a);
        lv_obj_set_style_bg_color(t->box, lv_color_hex(a->focused ? C_FOCUSED : C_PANEL), 0);
        lv_obj_set_style_border_color(t->box, lv_color_hex(a->status == agentsdeck_link_v1_Status_STATUS_WAITING ? C_ACCENT : C_LINE), 0);
        lv_obj_set_style_bg_color(t->stripe, lv_color_hex(col), 0);

        char age[16] = "";
        if (a->status_since_ms > 0) {
            format_age(now_epoch_ms - a->status_since_ms, age, sizeof(age));
            lv_label_set_text_fmt(t->badge, "%s  %s", status_word(a), age);
        } else {
            lv_label_set_text(t->badge, status_word(a));
        }
        lv_obj_set_style_text_color(t->badge, lv_color_hex(col), 0);

        lv_label_set_text(t->title, a->title[0] ? a->title : a->id);

        char meta[192];
        build_activity_line(a, meta, sizeof(meta));
        lv_label_set_text(t->meta, meta);

        int pct = context_pct(a);
        if (a->has_context && a->context.window > 0) {
            lv_obj_set_hidden(t->bar, false);
            lv_bar_set_value(t->bar, pct, LV_ANIM_OFF);
            lv_obj_set_style_bg_color(t->bar, lv_color_hex(pct >= 80 ? C_ACCENT : col), LV_PART_INDICATOR);
        } else {
            lv_obj_set_hidden(t->bar, true);
        }
    }

    // Detail card
    if (s_open_id[0]) {
        const agentsdeck_link_v1_Agent *a = agents_find(s, s_open_id);
        if (!a) {
            s_open_id[0] = '\0';
            lv_screen_load(s_grid_scr);
        } else {
            lv_label_set_text(s_card_title, a->title[0] ? a->title : a->id);
            lv_label_set_text_fmt(s_card_sub, "Slot %u  |  %s  |  %s  |  %s",
                                  (unsigned)a->slot,
                                  a->folder[0] ? a->folder : "-",
                                  a->branch[0] ? a->branch : "-",
                                  a->model_label[0] ? a->model_label : (a->model[0] ? a->model : "-"));

            uint32_t col = status_color(a);
            lv_obj_set_style_text_color(s_card_status, lv_color_hex(col), 0);
            if (a->status_since_ms > 0) {
                char age[16];
                format_age(now_epoch_ms - a->status_since_ms, age, sizeof(age));
                lv_label_set_text_fmt(s_card_status, "%s (%s)", status_word(a), age);
            } else {
                lv_label_set_text(s_card_status, status_word(a));
            }

            if (a->has_context && a->context.window > 0) {
                lv_label_set_text_fmt(s_card_ctx, "Context: %" PRId64 "k / %" PRId64 "k (%d%%)",
                                      a->context.used / 1000, a->context.window / 1000, context_pct(a));
            } else {
                lv_label_set_text(s_card_ctx, "");
            }

            if (a->status == agentsdeck_link_v1_Status_STATUS_WAITING && a->has_waiting) {
                lv_label_set_text_fmt(s_card_detail, "%s\n\n%s",
                                      a->waiting.title, a->waiting.detail);
            } else if (a->status == agentsdeck_link_v1_Status_STATUS_ERROR && a->error[0]) {
                lv_label_set_text(s_card_detail, a->error);
            } else {
                char act[192];
                build_activity_line(a, act, sizeof(act));
                lv_label_set_text(s_card_detail, act[0] ? act : "Idle");
            }

            if (a->status == agentsdeck_link_v1_Status_STATUS_RUNNING) {
                lv_obj_set_hidden(s_card_interrupt_btn, false);
            } else {
                lv_obj_set_hidden(s_card_interrupt_btn, true);
            }

            bool show_opts = (a->status == agentsdeck_link_v1_Status_STATUS_WAITING && a->has_waiting && a->waiting.options_count > 0);
            if (show_opts) {
                snprintf(s_open_prompt_id, sizeof(s_open_prompt_id), "%s", a->waiting.id);
            }
            for (int i = 0; i < 6; i++) {
                if (show_opts && i < (int)a->waiting.options_count) {
                    snprintf(s_open_opt_keys[i], sizeof(s_open_opt_keys[i]), "%s", a->waiting.options[i].key);
                    lv_label_set_text(s_card_opt_lbls[i],
                                      a->waiting.options[i].label[0] ? a->waiting.options[i].label : a->waiting.options[i].key);
                    lv_obj_set_hidden(s_card_opt_btns[i], false);
                } else {
                    lv_obj_set_hidden(s_card_opt_btns[i], true);
                }
            }
        }
    }

    agents_unlock();
}

static void ui_task(void *arg)
{
    (void)arg;
    for (;;) {
        if (display_jc_lock(1000)) {
            refresh_ui();
            display_jc_unlock();
        }
        vTaskDelay(pdMS_TO_TICKS(50));
    }
}

esp_err_t ui_deck_start(void)
{
    if (!display_jc_lock(2000)) {
        return ESP_ERR_TIMEOUT;
    }

    lv_indev_t *indev = lv_indev_create();
    lv_indev_set_type(indev, LV_INDEV_TYPE_POINTER);
    lv_indev_set_read_cb(indev, read_touch_cb);

    build_grid_screen();
    build_card_screen();
    lv_screen_load(s_grid_scr);
    display_jc_unlock();

    BaseType_t ok = xTaskCreatePinnedToCore(ui_task, "ui_deck", 8192, NULL, 5, NULL, 0);
    if (ok != pdPASS) return ESP_ERR_NO_MEM;

    ESP_LOGI(TAG, "Deck UI started (%dx%d landscape, 4x4 grid)", JC8012_LANDSCAPE_W, JC8012_LANDSCAPE_H);
    return ESP_OK;
}
