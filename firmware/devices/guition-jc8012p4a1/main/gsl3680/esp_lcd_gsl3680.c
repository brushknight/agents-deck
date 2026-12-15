/*
 * SPDX-FileCopyrightText: 2022-2025 Espressif Systems (Shanghai) CO LTD
 * SPDX-License-Identifier: Apache-2.0
 *
 * GSL3680 I2C touch driver for esp_lcd_touch (Guition JC8012P4A1).
 */

#include <stdlib.h>
#include <string.h>

#include "driver/gpio.h"
#include "esp_check.h"
#include "esp_lcd_gsl3680.h"
#include "esp_lcd_gsl3680_fw.h"
#include "esp_lcd_panel_io.h"
#include "esp_lcd_touch.h"
#include "esp_log.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"

static const char *TAG = "gsl3680";

#define GSL3680_REG_DATA        0x80
#define GSL3680_REG_POINT_START 0x84
#define GSL3680_REG_STATUS      0xBC
#define GSL3680_REG_CLOCK       0xE4
#define GSL3680_REG_RESET       0xE0
#define GSL3680_REG_PAGE        0xF0

static esp_err_t gsl3680_write_u8(esp_lcd_panel_io_handle_t io, uint8_t reg, uint8_t val)
{
    return esp_lcd_panel_io_tx_param(io, reg, &val, 1);
}

static esp_err_t gsl3680_write_u32_le(esp_lcd_panel_io_handle_t io, uint8_t reg, uint32_t val)
{
    uint8_t buf[4] = {
        (uint8_t)(val & 0xFFU),
        (uint8_t)((val >> 8) & 0xFFU),
        (uint8_t)((val >> 16) & 0xFFU),
        (uint8_t)((val >> 24) & 0xFFU),
    };
    return esp_lcd_panel_io_tx_param(io, reg, buf, sizeof(buf));
}

static esp_err_t gsl3680_hw_reset(esp_lcd_touch_handle_t tp)
{
    if (tp->config.rst_gpio_num == GPIO_NUM_NC) {
        return ESP_OK;
    }
    ESP_RETURN_ON_ERROR(gpio_set_level(tp->config.rst_gpio_num, tp->config.levels.reset), TAG, "rst low");
    vTaskDelay(pdMS_TO_TICKS(20));
    ESP_RETURN_ON_ERROR(gpio_set_level(tp->config.rst_gpio_num, !tp->config.levels.reset), TAG, "rst high");
    vTaskDelay(pdMS_TO_TICKS(20));
    return ESP_OK;
}

static esp_err_t gsl3680_clr_reg(esp_lcd_panel_io_handle_t io)
{
    ESP_RETURN_ON_ERROR(gsl3680_write_u8(io, GSL3680_REG_RESET, 0x88), TAG, "clr E0=88");
    vTaskDelay(pdMS_TO_TICKS(20));
    ESP_RETURN_ON_ERROR(gsl3680_write_u8(io, GSL3680_REG_DATA, 0x03), TAG, "clr 80=03");
    vTaskDelay(pdMS_TO_TICKS(5));
    ESP_RETURN_ON_ERROR(gsl3680_write_u8(io, GSL3680_REG_CLOCK, 0x04), TAG, "clr E4=04");
    vTaskDelay(pdMS_TO_TICKS(5));
    ESP_RETURN_ON_ERROR(gsl3680_write_u8(io, GSL3680_REG_RESET, 0x00), TAG, "clr E0=00");
    vTaskDelay(pdMS_TO_TICKS(20));
    return ESP_OK;
}

static esp_err_t gsl3680_reset_chip(esp_lcd_panel_io_handle_t io)
{
    ESP_RETURN_ON_ERROR(gsl3680_write_u8(io, GSL3680_REG_RESET, 0x88), TAG, "rst E0=88");
    vTaskDelay(pdMS_TO_TICKS(10));
    ESP_RETURN_ON_ERROR(gsl3680_write_u8(io, GSL3680_REG_CLOCK, 0x04), TAG, "rst E4=04");
    vTaskDelay(pdMS_TO_TICKS(10));
    ESP_RETURN_ON_ERROR(gsl3680_write_u32_le(io, GSL3680_REG_STATUS, 0x00000000U), TAG, "rst BC=0");
    vTaskDelay(pdMS_TO_TICKS(10));
    return ESP_OK;
}

static esp_err_t gsl3680_load_fw(esp_lcd_panel_io_handle_t io)
{
    const size_t count = sizeof(GSLX680_FW) / sizeof(GSLX680_FW[0]);
    for (size_t i = 0; i < count; i++) {
        uint8_t reg = (uint8_t)GSLX680_FW[i].offset;
        uint32_t val = GSLX680_FW[i].val;
        if (reg == GSL3680_REG_PAGE) {
            ESP_RETURN_ON_ERROR(gsl3680_write_u8(io, reg, (uint8_t)(val & 0xFFU)), TAG, "fw page");
        } else {
            ESP_RETURN_ON_ERROR(gsl3680_write_u32_le(io, reg, val), TAG, "fw word");
        }
    }
    return ESP_OK;
}

static esp_err_t gsl3680_startup_chip(esp_lcd_panel_io_handle_t io)
{
    ESP_RETURN_ON_ERROR(gsl3680_write_u8(io, GSL3680_REG_RESET, 0x00), TAG, "start E0=00");
    vTaskDelay(pdMS_TO_TICKS(10));
    return ESP_OK;
}

static esp_err_t gsl3680_read_data(esp_lcd_touch_handle_t tp)
{
    uint8_t touch_num = 0;
    ESP_RETURN_ON_ERROR(esp_lcd_panel_io_rx_param(tp->io, GSL3680_REG_DATA, &touch_num, 1), TAG, "read count");
    touch_num &= 0x0FU;

    if (touch_num > CONFIG_ESP_LCD_TOUCH_MAX_POINTS) {
        touch_num = CONFIG_ESP_LCD_TOUCH_MAX_POINTS;
    }

    uint8_t buf[CONFIG_ESP_LCD_TOUCH_MAX_POINTS * 4] = {0};
    if (touch_num > 0) {
        ESP_RETURN_ON_ERROR(esp_lcd_panel_io_rx_param(tp->io, GSL3680_REG_POINT_START, buf, touch_num * 4), TAG, "read pts");
    }

    portENTER_CRITICAL(&tp->data.lock);
    tp->data.points = touch_num;
    for (uint8_t i = 0; i < touch_num; i++) {
        const uint8_t *p = &buf[i * 4];
        uint16_t y = (uint16_t)(((uint16_t)(p[1] & 0x0FU) << 8) | p[0]);
        uint16_t x = (uint16_t)(((uint16_t)(p[3] & 0x0FU) << 8) | p[2]);
        uint8_t id = (uint8_t)(p[3] >> 4);
        tp->data.coords[i].x = x;
        tp->data.coords[i].y = y;
        tp->data.coords[i].strength = 100;
        tp->data.coords[i].track_id = id;
    }
    portEXIT_CRITICAL(&tp->data.lock);

    return ESP_OK;
}

static bool gsl3680_get_xy(esp_lcd_touch_handle_t tp, uint16_t *x, uint16_t *y, uint16_t *strength,
                           uint8_t *point_num, uint8_t max_point_num)
{
    portENTER_CRITICAL(&tp->data.lock);
    uint8_t n = tp->data.points;
    if (n > max_point_num) {
        n = max_point_num;
    }
    for (uint8_t i = 0; i < n; i++) {
        x[i] = tp->data.coords[i].x;
        y[i] = tp->data.coords[i].y;
        if (strength) {
            strength[i] = tp->data.coords[i].strength;
        }
    }
    *point_num = n;
    portEXIT_CRITICAL(&tp->data.lock);
    return n > 0;
}

static esp_err_t gsl3680_del(esp_lcd_touch_handle_t tp)
{
    if (tp->config.rst_gpio_num != GPIO_NUM_NC) {
        gpio_reset_pin(tp->config.rst_gpio_num);
    }
    free(tp);
    return ESP_OK;
}

esp_err_t esp_lcd_touch_new_i2c_gsl3680(const esp_lcd_panel_io_handle_t io,
                                        const esp_lcd_touch_config_t *config,
                                        esp_lcd_touch_handle_t *out_touch)
{
    ESP_RETURN_ON_FALSE(io && config && out_touch, ESP_ERR_INVALID_ARG, TAG, "invalid arg");

    esp_lcd_touch_handle_t tp = calloc(1, sizeof(esp_lcd_touch_t));
    ESP_RETURN_ON_FALSE(tp, ESP_ERR_NO_MEM, TAG, "no mem");

    tp->io = io;
    tp->read_data = gsl3680_read_data;
    tp->get_xy = gsl3680_get_xy;
    tp->del = gsl3680_del;
    tp->data.lock.owner = portMUX_FREE_VAL;
    tp->data.lock.count = 0;
    memcpy(&tp->config, config, sizeof(esp_lcd_touch_config_t));

    if (tp->config.rst_gpio_num != GPIO_NUM_NC) {
        gpio_config_t rst_cfg = {
            .pin_bit_mask = BIT64(tp->config.rst_gpio_num),
            .mode = GPIO_MODE_OUTPUT,
        };
        ESP_RETURN_ON_ERROR(gpio_config(&rst_cfg), TAG, "rst gpio");
    }

    esp_err_t err = gsl3680_hw_reset(tp);
    if (err == ESP_OK) err = gsl3680_clr_reg(io);
    if (err == ESP_OK) err = gsl3680_reset_chip(io);
    if (err == ESP_OK) err = gsl3680_load_fw(io);
    if (err == ESP_OK) err = gsl3680_startup_chip(io);
    if (err == ESP_OK) err = gsl3680_reset_chip(io);
    if (err == ESP_OK) err = gsl3680_startup_chip(io);

    if (err != ESP_OK) {
        ESP_LOGE(TAG, "GSL3680 init failed: %s", esp_err_to_name(err));
        gsl3680_del(tp);
        return err;
    }

    *out_touch = tp;
    ESP_LOGI(TAG, "GSL3680 initialized (%zu fw entries)", sizeof(GSLX680_FW) / sizeof(GSLX680_FW[0]));
    return ESP_OK;
}
