# Waveshare 86 Smart Box (ESP32-P4-WIFI6-Touch-LCD-4B) — agents-deck client

agents-deck firmware for the **Waveshare 86 Smart Box** (`ESP32-P4-WIFI6-Touch-LCD-4B`, 4" `720×720` MIPI-DSI with automatic `ST7703` / `JD9365DA` panel probe, GT911 touch).

Built for ESP32-P4 chips before revision 3 (`CONFIG_ESP32P4_SELECTS_REV_LESS_V3`); a board with a revision 3 chip needs a different build.

## USB-C Ports (Flash & Operation)

- **Bottom USB-C (CH343 USB-UART, `/dev/cu.wchusbserial…`)**: **Flashing AND Deck Link operation** (`UART0`, `TX=GPIO37`, `RX=GPIO38` @ 115200 baud). Console logs are disabled (`CONFIG_ESP_CONSOLE_NONE=y`, `CONFIG_BOOTLOADER_LOG_LEVEL_NONE=y`) so the serial stream stays clean for Deck Link framing.
- **Top USB-C**: USB-OTG High-Speed (not USB-Serial/JTAG; not used for flashing or serial Deck Link).

## Build & Flash

Requires ESP-IDF v5.3+ (tested with ESP-IDF 6.1.1):

```sh
source <path-to-esp-idf>/export.sh
idf.py set-target esp32p4
idf.py build
idf.py -p /dev/cu.wchusbserialXXXX flash
```

## Deck Link Check & Live Connection

```sh
cd ../../../backend
go run ./cmd/agentctl link check /dev/cu.wchusbserialXXXX --seconds 10
go run ./cmd/agentctl link add /dev/cu.wchusbserialXXXX
```

## Optional Wi-Fi Transport (ESP32-C6 + TLS 1.3)

The firmware includes `p4_net_link` (ESP-Hosted over the onboard ESP32-C6 via SDIO @ 40 MHz, mDNS `.local` discovery, and TLS 1.3 client authentication). Provision Wi-Fi credentials and pair once while connected via the bottom USB-C port (`agentctl serve` running):

```sh
agentctl link wifi waveshare-86-smart-box-<id> --ssid "<YOUR_SSID>" --password "<YOUR_PASSWORD>"
agentctl link pair waveshare-86-smart-box-<id>
```

Credentials and the issued device certificate are stored in NVS (`decklink` namespace), so subsequent boots can connect over Wi-Fi without USB. On boot, `p4_net_link` checks the onboard ESP32-C6 coprocessor firmware and automatically updates it to `3.1.0` over SDIO if an older version is installed.

## Hardware check

- `720×720` ST7703 MIPI-DSI display (`AGENTS DECK` 4×4 grid) verified on hardware.
- GT911 capacitive touch (`0x5d`, reset `GPIO23`) verified on hardware.
- `agentctl link check /dev/cu.wchusbserial1101 --seconds 10` passed (`9 pongs`, `all checks passed`) with `p4_net_link` Wi-Fi enabled.
