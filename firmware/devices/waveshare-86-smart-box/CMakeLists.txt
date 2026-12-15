# Waveshare 86 Smart Box (ESP32-P4-WIFI6-Touch-LCD-4B, 720x720) - agents-deck Deck Link client
cmake_minimum_required(VERSION 3.16)

set(EXTRA_COMPONENT_DIRS
    "${CMAKE_CURRENT_LIST_DIR}/../../deck-link"
    "${CMAKE_CURRENT_LIST_DIR}/../p4-common"
)

include($ENV{IDF_PATH}/tools/cmake/project.cmake)
project(agents_deck_waveshare_86)

if(TARGET __idf_waveshare__esp32_p4_wifi6_touch_lcd_4b)
    target_compile_definitions(__idf_waveshare__esp32_p4_wifi6_touch_lcd_4b PRIVATE
        ESP_LCD_COLOR_SPACE_RGB=LCD_RGB_ELEMENT_ORDER_RGB
    )
    foreach(comp esp_driver_ledc esp_driver_i2s esp_driver_i2c esp_driver_sdmmc esp_driver_spi)
        if(TARGET idf::${comp})
            target_link_libraries(__idf_waveshare__esp32_p4_wifi6_touch_lcd_4b PRIVATE idf::${comp})
        endif()
    endforeach()
endif()
