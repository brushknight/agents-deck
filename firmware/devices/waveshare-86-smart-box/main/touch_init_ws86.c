#include "touch_init_ws86.h"

#include "board_pins.h"
#include "bsp/esp32_p4_wifi6_touch_lcd_4b.h"
#include "driver/gpio.h"
#include "driver/i2c_master.h"
#include "esp_lcd_panel_io.h"
#include "esp_lcd_touch.h"
#include "esp_lcd_touch_gt911.h"
#include "esp_log.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"

static const char *TAG = "touch_ws86";

static esp_lcd_touch_handle_t s_touch = NULL;

static esp_err_t gt911_reset_pulse(void)
{
    gpio_config_t rst_cfg = {
        .pin_bit_mask = BIT64(WS86_TOUCH_RST_GPIO),
        .mode = GPIO_MODE_OUTPUT,
    };
    esp_err_t err = gpio_config(&rst_cfg);
    if (err != ESP_OK) return err;

    gpio_set_level(WS86_TOUCH_RST_GPIO, 0);
    vTaskDelay(pdMS_TO_TICKS(20));
    gpio_set_level(WS86_TOUCH_RST_GPIO, 1);
    vTaskDelay(pdMS_TO_TICKS(140));
    return ESP_OK;
}

static esp_err_t gt911_probe_addr(i2c_master_bus_handle_t bus, uint16_t *out_addr)
{
    static const uint16_t addrs[] = {
        ESP_LCD_TOUCH_IO_I2C_GT911_ADDRESS,
        ESP_LCD_TOUCH_IO_I2C_GT911_ADDRESS_BACKUP,
    };
    for (size_t i = 0; i < sizeof(addrs) / sizeof(addrs[0]); i++) {
        if (i2c_master_probe(bus, addrs[i], 50) == ESP_OK) {
            *out_addr = addrs[i];
            return ESP_OK;
        }
    }
    return ESP_ERR_NOT_FOUND;
}

esp_err_t touch_ws86_init(void)
{
    esp_err_t err = bsp_i2c_init();
    if (err != ESP_OK) return err;

    i2c_master_bus_handle_t bus = bsp_i2c_get_handle();
    if (!bus) return ESP_ERR_INVALID_STATE;

    for (int attempt = 0; attempt < 6; attempt++) {
        if (attempt > 0) vTaskDelay(pdMS_TO_TICKS(200));

        err = gt911_reset_pulse();
        if (err != ESP_OK) continue;

        uint16_t addr = 0;
        err = gt911_probe_addr(bus, &addr);
        if (err != ESP_OK) continue;

        esp_lcd_panel_io_i2c_config_t io_cfg = ESP_LCD_TOUCH_IO_I2C_GT911_CONFIG();
        io_cfg.dev_addr = addr;
        io_cfg.scl_speed_hz = CONFIG_BSP_I2C_CLK_SPEED_HZ;

        esp_lcd_panel_io_handle_t io = NULL;
        err = esp_lcd_new_panel_io_i2c(bus, &io_cfg, &io);
        if (err != ESP_OK) continue;

        const esp_lcd_touch_config_t tp_cfg = {
            .x_max = WS86_LCD_H_RES,
            .y_max = WS86_LCD_V_RES,
            .rst_gpio_num = GPIO_NUM_NC,
            .int_gpio_num = GPIO_NUM_NC,
            .levels = { .reset = 0, .interrupt = 0 },
            .flags = { .swap_xy = 0, .mirror_x = 0, .mirror_y = 0 },
        };
        err = esp_lcd_touch_new_i2c_gt911(io, &tp_cfg, &s_touch);
        if (err == ESP_OK) {
            ESP_LOGI(TAG, "GT911 touch initialized at 0x%02x (%dx%d)", addr, WS86_LCD_H_RES, WS86_LCD_V_RES);
            return ESP_OK;
        }
        esp_lcd_panel_io_del(io);
    }

    ESP_LOGE(TAG, "GT911 init failed after retries: %s", esp_err_to_name(err));
    return err;
}

bool touch_ws86_read(int *x, int *y)
{
    if (!s_touch) return false;
    if (esp_lcd_touch_read_data(s_touch) != ESP_OK) return false;

    esp_lcd_touch_point_data_t pt[1] = {0};
    uint8_t count = 0;
    if (esp_lcd_touch_get_data(s_touch, pt, &count, 1) != ESP_OK || count == 0) {
        return false;
    }

    int tx = (int)pt[0].x;
    int ty = (int)pt[0].y;
    if (tx < 0) tx = 0;
    if (tx >= WS86_LCD_H_RES) tx = WS86_LCD_H_RES - 1;
    if (ty < 0) ty = 0;
    if (ty >= WS86_LCD_V_RES) ty = WS86_LCD_V_RES - 1;

    if (x) *x = tx;
    if (y) *y = ty;
    return true;
}
