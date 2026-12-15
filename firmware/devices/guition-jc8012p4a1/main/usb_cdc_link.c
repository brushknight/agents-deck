#include "usb_cdc_link.h"

#include "driver/usb_serial_jtag.h"
#include "esp_log.h"

static const char *TAG = "usb_cdc_link";

esp_err_t usb_cdc_link_init(void)
{
    // 4 KiB each way: a Deck Link frame is at most DECK_LINK_MAX_FRAME.
    usb_serial_jtag_driver_config_t usb = {
        .rx_buffer_size = 4096,
        .tx_buffer_size = 4096,
    };
    esp_err_t err = usb_serial_jtag_driver_install(&usb);
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "usb_serial_jtag_driver_install failed: %s", esp_err_to_name(err));
        return err;
    }
    ESP_LOGI(TAG, "USB Serial/JTAG ready: top USB-C (USB Full Speed) is the Deck Link port.");
    return ESP_OK;
}

int usb_cdc_link_read(uint8_t *buf, size_t len, uint32_t timeout_ms)
{
    if (!buf || len == 0) return 0;
    return usb_serial_jtag_read_bytes(buf, (uint32_t)len, timeout_ms);
}

size_t usb_cdc_link_write(const uint8_t *data, size_t len, void *ctx)
{
    (void)ctx;
    if (!data || len == 0) return 0;
    int n = usb_serial_jtag_write_bytes(data, len, 50);
    return n > 0 ? (size_t)n : 0;
}

bool usb_cdc_link_connected(void)
{
    return usb_serial_jtag_is_connected();
}
