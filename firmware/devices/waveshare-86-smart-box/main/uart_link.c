#include "uart_link.h"

#include "board_pins.h"
#include "driver/uart.h"
#include "esp_log.h"
#include "freertos/FreeRTOS.h"
#include "freertos/semphr.h"

static const char *TAG = "uart_link";
static SemaphoreHandle_t s_tx_lock = NULL;

esp_err_t uart_link_init(void)
{
    s_tx_lock = xSemaphoreCreateMutex();
    if (!s_tx_lock) return ESP_ERR_NO_MEM;

    uart_config_t cfg = {
        .baud_rate = WS86_LINK_BAUD,
        .data_bits = UART_DATA_8_BITS,
        .parity = UART_PARITY_DISABLE,
        .stop_bits = UART_STOP_BITS_1,
        .flow_ctrl = UART_HW_FLOWCTRL_DISABLE,
        .source_clk = UART_SCLK_DEFAULT,
    };
    esp_err_t err = uart_driver_install(WS86_LINK_UART_NUM, 4096, 4096, 0, NULL, 0);
    if (err != ESP_OK) return err;
    err = uart_param_config(WS86_LINK_UART_NUM, &cfg);
    if (err != ESP_OK) return err;
    err = uart_set_pin(WS86_LINK_UART_NUM, WS86_LINK_TX_GPIO, WS86_LINK_RX_GPIO,
                       UART_PIN_NO_CHANGE, UART_PIN_NO_CHANGE);
    if (err != ESP_OK) return err;

    ESP_LOGI(TAG, "UART%d Deck Link ready (TX=%d RX=%d @ %d baud)",
             (int)WS86_LINK_UART_NUM, (int)WS86_LINK_TX_GPIO, (int)WS86_LINK_RX_GPIO, WS86_LINK_BAUD);
    return ESP_OK;
}

int uart_link_read(uint8_t *buf, size_t max_len, uint32_t timeout_ms)
{
    return uart_read_bytes(WS86_LINK_UART_NUM, buf, max_len, pdMS_TO_TICKS(timeout_ms));
}

size_t uart_link_write(const uint8_t *data, size_t len, void *user)
{
    (void)user;
    if (!s_tx_lock || !data || len == 0) return 0;
    xSemaphoreTake(s_tx_lock, portMAX_DELAY);
    int n = uart_write_bytes(WS86_LINK_UART_NUM, data, len);
    xSemaphoreGive(s_tx_lock);
    return n > 0 ? (size_t)n : 0;
}
