#pragma once

#include <stdbool.h>
#include <stdint.h>

#include "deck_link.h"

#define AGENTS_MAX 16

typedef enum {
    LINK_WAITING,      // no Welcome yet
    LINK_NOT_APPROVED, // daemon knows the board, waiting for approval
    LINK_ONLINE,
    LINK_OFFLINE,      // was online, then timed out
} link_status_t;

typedef struct {
    uint32_t version;
    link_status_t link;
    agentsdeck_link_v1_Scope scope;
    char device_name[40];
    int64_t clock_offset_ms;
    char message[96];
    uint32_t message_until_ms;
    int count;
    agentsdeck_link_v1_Agent *agents[AGENTS_MAX]; // sorted by slot
} agents_t;

void agents_init(void);
agents_t *agents_lock(void);
void agents_unlock(void);

void agents_put(agents_t *s, const agentsdeck_link_v1_Agent *a);
void agents_remove(agents_t *s, const char *id);
void agents_snapshot_begin(agents_t *s);
void agents_snapshot_end(agents_t *s);
void agents_say(agents_t *s, const char *text, uint32_t ms);

const agentsdeck_link_v1_Agent *agents_find(const agents_t *s, const char *id);
const agentsdeck_link_v1_Agent *agents_find_slot(const agents_t *s, uint32_t slot);
uint32_t agents_now_ms(void);
