#pragma once

#include <stdbool.h>
#include "esp_err.h"

#ifdef __cplusplus
extern "C" {
#endif

typedef enum {
    LINK_ACTION_ANSWER,
    LINK_ACTION_FOCUS,
    LINK_ACTION_INTERRUPT,
} link_action_kind_t;

typedef struct {
    link_action_kind_t kind;
    char agent_id[16];
    char prompt_id[20];
    char key[12];
} link_action_t;

esp_err_t link_task_start(void);
bool link_send(const link_action_t *action);

#ifdef __cplusplus
}
#endif
