#include "esp_log.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"

#include "display_init_ws86.h"
#include "link_task.h"
#include "touch_init_ws86.h"
#include "ui_deck.h"

static const char *TAG = "main";

void app_main(void)
{
    ESP_LOGI(TAG, "agents-deck Waveshare 86 Smart Box (720x720 MIPI-DSI + GT911 + UART Deck Link)");

    esp_err_t err = link_task_start();
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "link_task_start failed: %s", esp_err_to_name(err));
        return;
    }

    err = display_ws86_init();
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "display_ws86_init failed: %s", esp_err_to_name(err));
        return;
    }

    err = touch_ws86_init();
    if (err != ESP_OK) {
        ESP_LOGW(TAG, "touch_ws86_init failed (%s); continuing without touch", esp_err_to_name(err));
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
