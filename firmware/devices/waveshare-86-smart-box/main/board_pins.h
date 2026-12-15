#pragma once

#include "driver/gpio.h"
#include "driver/uart.h"

// Waveshare 86 Smart Box (ESP32-P4-WIFI6-Touch-LCD-4B)
#define WS86_LCD_H_RES 720
#define WS86_LCD_V_RES 720

// GT911 hardware reset (BSP 3.x declares it NC; 4B board uses GPIO23)
#define WS86_TOUCH_RST_GPIO GPIO_NUM_23

// Deck Link UART0 transport (shares USB-UART CH343 port; console logs disabled)
#define WS86_LINK_UART_NUM UART_NUM_0
#define WS86_LINK_TX_GPIO  GPIO_NUM_37
#define WS86_LINK_RX_GPIO  GPIO_NUM_38
#define WS86_LINK_BAUD     115200
