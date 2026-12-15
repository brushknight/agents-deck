#include "agents.h"

#include <stdio.h>
#include <string.h>

#include "esp_heap_caps.h"
#include "esp_timer.h"
#include "freertos/FreeRTOS.h"
#include "freertos/semphr.h"

static agents_t s_state;
static SemaphoreHandle_t s_lock;
static bool s_seen[AGENTS_MAX];
static bool s_in_snapshot;
static agentsdeck_link_v1_Agent *s_pool[AGENTS_MAX];
static bool s_used[AGENTS_MAX];

void agents_init(void)
{
    s_lock = xSemaphoreCreateMutex();
    for (int i = 0; i < AGENTS_MAX; i++) {
        s_pool[i] = heap_caps_calloc(1, sizeof(agentsdeck_link_v1_Agent), MALLOC_CAP_SPIRAM);
    }
}

agents_t *agents_lock(void)
{
    xSemaphoreTake(s_lock, portMAX_DELAY);
    return &s_state;
}

void agents_unlock(void)
{
    xSemaphoreGive(s_lock);
}

uint32_t agents_now_ms(void)
{
    return (uint32_t)(esp_timer_get_time() / 1000ULL);
}

static int index_of(const agents_t *s, const char *id)
{
    for (int i = 0; i < s->count; i++) {
        if (strcmp(s->agents[i]->id, id) == 0) {
            return i;
        }
    }
    return -1;
}

static void release(agentsdeck_link_v1_Agent *a)
{
    for (int i = 0; i < AGENTS_MAX; i++) {
        if (s_pool[i] == a) {
            s_used[i] = false;
        }
    }
}

static void remove_at(agents_t *s, int i)
{
    release(s->agents[i]);
    memmove(&s->agents[i], &s->agents[i + 1], (size_t)(s->count - i - 1) * sizeof(s->agents[0]));
    memmove(&s_seen[i], &s_seen[i + 1], (size_t)(s->count - i - 1) * sizeof(s_seen[0]));
    s->count--;
}

void agents_put(agents_t *s, const agentsdeck_link_v1_Agent *a)
{
    int i = index_of(s, a->id);
    agentsdeck_link_v1_Agent *rec = NULL;
    if (i >= 0) {
        rec = s->agents[i];
        memmove(&s->agents[i], &s->agents[i + 1], (size_t)(s->count - i - 1) * sizeof(s->agents[0]));
        memmove(&s_seen[i], &s_seen[i + 1], (size_t)(s->count - i - 1) * sizeof(s_seen[0]));
        s->count--;
    } else {
        for (int k = 0; k < AGENTS_MAX && !rec; k++) {
            if (!s_used[k] && s_pool[k]) {
                s_used[k] = true;
                rec = s_pool[k];
            }
        }
        if (!rec) return;
    }

    *rec = *a;
    int at = 0;
    while (at < s->count && s->agents[at]->slot <= a->slot) {
        at++;
    }
    memmove(&s->agents[at + 1], &s->agents[at], (size_t)(s->count - at) * sizeof(s->agents[0]));
    memmove(&s_seen[at + 1], &s_seen[at], (size_t)(s->count - at) * sizeof(s_seen[0]));
    s->agents[at] = rec;
    s_seen[at] = true;
    s->count++;
    s->version++;
}

void agents_remove(agents_t *s, const char *id)
{
    int i = index_of(s, id);
    if (i >= 0) {
        remove_at(s, i);
        s->version++;
    }
}

void agents_snapshot_begin(agents_t *s)
{
    s_in_snapshot = true;
    for (int i = 0; i < s->count; i++) {
        s_seen[i] = false;
    }
}

void agents_snapshot_end(agents_t *s)
{
    if (!s_in_snapshot) return;
    s_in_snapshot = false;
    for (int i = s->count - 1; i >= 0; i--) {
        if (!s_seen[i]) {
            remove_at(s, i);
        }
    }
    s->version++;
}

void agents_say(agents_t *s, const char *text, uint32_t ms)
{
    snprintf(s->message, sizeof(s->message), "%s", text ? text : "");
    s->message_until_ms = agents_now_ms() + ms;
    s->version++;
}

const agentsdeck_link_v1_Agent *agents_find(const agents_t *s, const char *id)
{
    int i = index_of(s, id);
    return i >= 0 ? s->agents[i] : NULL;
}

const agentsdeck_link_v1_Agent *agents_find_slot(const agents_t *s, uint32_t slot)
{
    for (int i = 0; i < s->count; i++) {
        if (s->agents[i]->slot == slot) {
            return s->agents[i];
        }
    }
    return NULL;
}
