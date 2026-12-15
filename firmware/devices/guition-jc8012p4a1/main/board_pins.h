#pragma once
// Guition JC8012P4A1 (ESP32-P4) pin map.
// Checked on a real board; matches the Guition Arduino example (pins_config.h)
// and the ESPHome JC8012P4A1 model.

#include "driver/gpio.h"

#define JC8012_LCD_H_RES          800
#define JC8012_LCD_V_RES          1280

#define JC8012_BL_GPIO            GPIO_NUM_23
#define JC8012_LCD_RST_GPIO       GPIO_NUM_27
#define JC8012_MIPI_LDO_CHAN      3
#define JC8012_MIPI_LDO_MV        2500
#define JC8012_MIPI_DSI_LANE_NUM  2
#define JC8012_DSI_LANE_BITRATE_MBPS 1000  // V1 timing (checked on a real board)
#define JC8012_DPI_CLK_MHZ           60
#define JC8012_VSYNC_BACK_PORCH      8
#define JC8012_VSYNC_FRONT_PORCH     20

#define JC8012_TOUCH_I2C_NUM      I2C_NUM_0
#define JC8012_TOUCH_SDA_GPIO     GPIO_NUM_7
#define JC8012_TOUCH_SCL_GPIO     GPIO_NUM_8
#define JC8012_TOUCH_RST_GPIO     GPIO_NUM_22
#define JC8012_TOUCH_INT_GPIO     GPIO_NUM_21
#define JC8012_TOUCH_I2C_HZ       400000U
#define JC8012_TOUCH_ADDR         0x40
