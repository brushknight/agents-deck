# Hardware sources

The panel initialization commands and bounded DSI controller probe are adapted from
Waveshare's Apache-2.0 sources. The license is in `LICENSE-waveshare`; imported
files retain their copyright notices.

- ST7703 commands: [ESP32-P4-WIFI6-Touch-LCD-4B](https://github.com/waveshareteam/ESP32-P4-WIFI6-Touch-LCD-4B/tree/642bb78010b6a5782d3ee88fefcb08206391db9e/examples/arduino/libraries/board_config),
  `displays_config.h`.
- JD9365 commands and probe: [waveshare_boards](https://github.com/waveshareteam/waveshare_boards/tree/ea1460dd27fbe620810666b599d283141ce2b08b/boards/esp32_p4_wifi6_touch_lcd_4b),
  `jd9365_720_720_init.h`, `lcd_panel_probe.c`, `lcd_panel_probe.h`.

The board driver uses ESP-IDF's MIPI DSI/DPI API. It does not require Arduino_GFX,
LVGL, the factory application or the Board Manager runtime.
