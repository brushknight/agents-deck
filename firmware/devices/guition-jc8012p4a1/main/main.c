#include <stdio.h>
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"
#include "esp_log.h"
#include "esp_system.h"

#include "display_init_jc8012p4a1.h"
#include "link_task.h"
#include "touch_init_jc8012p4a1.h"
#include "ui_deck.h"

static const char *TAG = "main";

void app_main(void)
{
    ESP_LOGI(TAG, "agents-deck Guition JC8012P4A1 (MIPI-DSI + GSL3680 + LVGL + Deck Link)");
    ESP_LOGI(TAG, "Deck Link on top USB-C (native USB Serial/JTAG); logs on bottom USB-UART (CH340).");

    esp_err_t err = link_task_start();
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "link_task_start failed: %s", esp_err_to_name(err));
        return;
    }

    err = display_jc_init();
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "display_jc_init failed: %s", esp_err_to_name(err));
        return;
    }

    err = touch_jc_init();
    if (err != ESP_OK) {
        ESP_LOGW(TAG, "touch_jc_init failed (%s); continuing without touch", esp_err_to_name(err));
    }

    err = ui_deck_start();
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "ui_deck_start failed: %s", esp_err_to_name(err));
        return;
    }

    while (true) {
        vTaskDelay(pdMS_TO_TICKS(1000));
    }
}
