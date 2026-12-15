#include "display_init_ws86.h"

#include "board_pins.h"
#include "bsp/display.h"
#include "bsp/esp32_p4_wifi6_touch_lcd_4b.h"
#include "driver/gpio.h"
#include "esp_lcd_mipi_dsi.h"
#include "esp_lcd_panel_io.h"
#include "esp_lcd_panel_ops.h"
#include "esp_ldo_regulator.h"
#include "esp_log.h"
#include "esp_lv_adapter.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"
#include "lcd_panel_probe.h"
#include "panel_init.h"

static const char *TAG = "display_ws86";

static lv_display_t *s_disp = NULL;

void display_ws86_set_brightness(uint8_t percent)
{
    if (percent > 100) percent = 100;
    esp_err_t err = bsp_display_brightness_set(percent);
    if (err != ESP_OK) {
        ESP_LOGW(TAG, "bsp_display_brightness_set(%u) failed: %s", (unsigned)percent, esp_err_to_name(err));
    }
}

static esp_err_t create_probed_panel(esp_lcd_panel_handle_t *out_panel, esp_lcd_panel_io_handle_t *out_io)
{
    esp_ldo_channel_handle_t phy_pwr = NULL;
    esp_ldo_channel_config_t ldo_cfg = {
        .chan_id = 3,
        .voltage_mv = 2500,
    };
    esp_err_t err = esp_ldo_acquire_channel(&ldo_cfg, &phy_pwr);
    if (err != ESP_OK) return err;

    gpio_config_t rst_cfg = {
        .pin_bit_mask = 1ULL << GPIO_NUM_27,
        .mode = GPIO_MODE_OUTPUT,
    };
    gpio_config(&rst_cfg);
    gpio_set_level(GPIO_NUM_27, 1);
    vTaskDelay(pdMS_TO_TICKS(5));
    gpio_set_level(GPIO_NUM_27, 0);
    vTaskDelay(pdMS_TO_TICKS(10));
    gpio_set_level(GPIO_NUM_27, 1);
    vTaskDelay(pdMS_TO_TICKS(120));

    esp_lcd_dsi_bus_handle_t dsi = NULL;
    esp_lcd_dsi_bus_config_t bus_cfg = {
        .bus_id = 0,
        .num_data_lanes = 2,
        .lane_bit_rate_mbps = 480,
    };
    err = esp_lcd_new_dsi_bus(&bus_cfg, &dsi);
    if (err != ESP_OK) return err;

    esp_lcd_panel_io_handle_t io = NULL;
    esp_lcd_dbi_io_config_t dbi_cfg = {
        .virtual_channel = 0,
        .lcd_cmd_bits = 8,
        .lcd_param_bits = 8,
    };
    err = esp_lcd_new_panel_io_dbi(dsi, &dbi_cfg, &io);
    if (err != ESP_OK) return err;

    waveshare_lcd_panel_kind_t kind = WAVESHARE_LCD_PANEL_UNKNOWN;
    esp_err_t probe_err = waveshare_lcd_panel_probe(io, &kind);
    bool jd = (probe_err == ESP_OK && kind == WAVESHARE_LCD_PANEL_JD9365);
    if (probe_err != ESP_OK) {
        ESP_LOGW(TAG, "Panel probe failed (%s); resetting DSI and falling back to ST7703",
                 esp_err_to_name(probe_err));
        esp_lcd_panel_io_del(io);
        esp_lcd_del_dsi_bus(dsi);
        io = NULL;
        dsi = NULL;
        err = esp_lcd_new_dsi_bus(&bus_cfg, &dsi);
        if (err != ESP_OK) return err;
        err = esp_lcd_new_panel_io_dbi(dsi, &dbi_cfg, &io);
        if (err != ESP_OK) return err;
    } else {
        ESP_LOGI(TAG, "Detected Waveshare panel: %s", jd ? "JD9365DA" : "ST7703");
    }

    esp_lcd_dpi_panel_config_t dpi_cfg = {
        .virtual_channel = 0,
        .dpi_clk_src = MIPI_DSI_DPI_CLK_SRC_DEFAULT,
        .dpi_clock_freq_mhz = jd ? (240.0f / 7.0f) : 38.0f,
        .in_color_format = LCD_COLOR_FMT_RGB565,
        .out_color_format = LCD_COLOR_FMT_RGB565,
        .num_fbs = 2,
        .video_timing = {
            .h_size = WS86_LCD_H_RES,
            .v_size = WS86_LCD_V_RES,
            .hsync_pulse_width = jd ? 24 : 20,
            .hsync_back_porch = jd ? 30 : 50,
            .hsync_front_porch = jd ? 30 : 50,
            .vsync_pulse_width = jd ? 2 : 4,
            .vsync_back_porch = jd ? 16 : 20,
            .vsync_front_porch = jd ? 12 : 20,
        },
    };

    esp_lcd_panel_handle_t panel = NULL;
    err = esp_lcd_new_panel_dpi(dsi, &dpi_cfg, &panel);
    if (err != ESP_OK) return err;
    (void)esp_lcd_dpi_panel_enable_dma2d(panel);

    err = panel_send_init(io, jd);
    if (err != ESP_OK) return err;

    err = esp_lcd_panel_init(panel);
    if (err != ESP_OK) return err;

    *out_panel = panel;
    *out_io = io;
    return ESP_OK;
}

esp_err_t display_ws86_init(void)
{
    esp_err_t err = bsp_display_brightness_init();
    if (err != ESP_OK) return err;

    esp_lv_adapter_config_t adapter_cfg = ESP_LV_ADAPTER_DEFAULT_CONFIG();
    adapter_cfg.task_priority = 20;
    adapter_cfg.task_stack_size = 12288;
    adapter_cfg.task_core_id = 1;
    adapter_cfg.tick_period_ms = 5;
    adapter_cfg.task_max_delay_ms = 50;
    adapter_cfg.stack_in_psram = false;
    err = esp_lv_adapter_init(&adapter_cfg);
    if (err != ESP_OK) return err;

    esp_lcd_panel_handle_t panel = NULL;
    esp_lcd_panel_io_handle_t io = NULL;
    err = create_probed_panel(&panel, &io);
    if (err != ESP_OK || panel == NULL) {
        ESP_LOGE(TAG, "create_probed_panel failed: %s", esp_err_to_name(err));
        return (err == ESP_OK) ? ESP_FAIL : err;
    }

    (void)esp_lcd_panel_disp_on_off(panel, true);

    esp_lv_adapter_display_config_t disp_cfg = {
        .panel = panel,
        .panel_io = io,
        .profile = {
            .interface = ESP_LV_ADAPTER_PANEL_IF_MIPI_DSI,
            .rotation = ESP_LV_ADAPTER_ROTATE_0,
            .hor_res = WS86_LCD_H_RES,
            .ver_res = WS86_LCD_V_RES,
            .buffer_height = WS86_LCD_V_RES / 8,
            .use_psram = true,
            .enable_ppa_accel = false,
            .require_double_buffer = true,
        },
        .tear_avoid_mode = ESP_LV_ADAPTER_TEAR_AVOID_MODE_NONE,
        .te_sync = ESP_LV_ADAPTER_TE_SYNC_DISABLED(),
    };
    s_disp = esp_lv_adapter_register_display(&disp_cfg);
    if (!s_disp) return ESP_FAIL;

    err = esp_lv_adapter_start();
    if (err != ESP_OK) return err;

    display_ws86_set_brightness(100);
    ESP_LOGI(TAG, "Waveshare 86 display ready (%dx%d)", WS86_LCD_H_RES, WS86_LCD_V_RES);
    return ESP_OK;
}

bool display_ws86_lock(int32_t timeout_ms)
{
    return esp_lv_adapter_lock(timeout_ms) == ESP_OK;
}

void display_ws86_unlock(void)
{
    esp_lv_adapter_unlock();
}
