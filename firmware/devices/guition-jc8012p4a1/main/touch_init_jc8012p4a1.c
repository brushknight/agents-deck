// Guition JC8012P4A1 (ESP32-P4) touch driver:
// - I2C0 (SDA=7, SCL=8, 400 kHz)
// - GSL3680 capacitive touch controller (addr=0x40, RST=22, INT=21)
// - Maps native 800x1280 portrait touch coordinates to 1280x800 landscape

#include "touch_init_jc8012p4a1.h"

#include "board_pins.h"
#include "driver/i2c_master.h"
#include "esp_lcd_panel_io.h"
#include "esp_lcd_touch.h"
#include "esp_log.h"
#include "gsl3680/esp_lcd_gsl3680.h"

static const char *TAG = "touch_jc";

static esp_lcd_touch_handle_t s_touch = NULL;

esp_err_t touch_jc_init(void)
{
    i2c_master_bus_handle_t i2c_bus = NULL;
    i2c_master_bus_config_t bus_cfg = {
        .i2c_port = JC8012_TOUCH_I2C_NUM,
        .sda_io_num = JC8012_TOUCH_SDA_GPIO,
        .scl_io_num = JC8012_TOUCH_SCL_GPIO,
        .clk_source = I2C_CLK_SRC_DEFAULT,
        .glitch_ignore_cnt = 7,
        .flags.enable_internal_pullup = true,
    };
    esp_err_t err = i2c_new_master_bus(&bus_cfg, &i2c_bus);
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "i2c_new_master_bus failed: %s", esp_err_to_name(err));
        return err;
    }

    esp_lcd_panel_io_handle_t io = NULL;
    esp_lcd_panel_io_i2c_config_t io_cfg = ESP_LCD_TOUCH_IO_I2C_GSL3680_CONFIG();
    io_cfg.scl_speed_hz = JC8012_TOUCH_I2C_HZ;
    err = esp_lcd_new_panel_io_i2c(i2c_bus, &io_cfg, &io);
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "esp_lcd_new_panel_io_i2c failed: %s", esp_err_to_name(err));
        return err;
    }

    esp_lcd_touch_config_t tp_cfg = {
        .x_max = JC8012_LCD_H_RES,
        .y_max = JC8012_LCD_V_RES,
        .rst_gpio_num = JC8012_TOUCH_RST_GPIO,
        .int_gpio_num = JC8012_TOUCH_INT_GPIO,
        .levels = {
            .reset = 0,
            .interrupt = 0,
        },
        .flags = {
            .swap_xy = 0,
            .mirror_x = 0,
            .mirror_y = 0,
        },
    };
    err = esp_lcd_touch_new_i2c_gsl3680(io, &tp_cfg, &s_touch);
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "esp_lcd_touch_new_i2c_gsl3680 failed: %s", esp_err_to_name(err));
        return err;
    }

    ESP_LOGI(TAG, "GSL3680 touch initialized (I2C%d SDA=%d SCL=%d RST=%d INT=%d addr=0x%02x)",
             (int)JC8012_TOUCH_I2C_NUM, (int)JC8012_TOUCH_SDA_GPIO, (int)JC8012_TOUCH_SCL_GPIO,
             (int)JC8012_TOUCH_RST_GPIO, (int)JC8012_TOUCH_INT_GPIO, JC8012_TOUCH_ADDR);
    return ESP_OK;
}

bool touch_jc_read(int *x, int *y)
{
    if (!s_touch) return false;
    if (esp_lcd_touch_read_data(s_touch) != ESP_OK) return false;

    esp_lcd_touch_point_data_t pt[1] = {0};
    uint8_t count = 0;
    if (esp_lcd_touch_get_data(s_touch, pt, &count, 1) != ESP_OK || count == 0) {
        return false;
    }

    // Match PPA 270 deg CCW (90 deg CW) rotation: portrait (800x1280) -> landscape (1280x800).
    int lx = (int)pt[0].y;
    int ly = (JC8012_LCD_H_RES - 1) - (int)pt[0].x;
    if (lx < 0) lx = 0;
    if (lx >= JC8012_LCD_V_RES) lx = JC8012_LCD_V_RES - 1;
    if (ly < 0) ly = 0;
    if (ly >= JC8012_LCD_H_RES) ly = JC8012_LCD_H_RES - 1;

    if (x) *x = lx;
    if (y) *y = ly;
    return true;
}
