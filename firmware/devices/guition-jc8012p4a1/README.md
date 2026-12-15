# Guition JC8012P4A1 (ESP32-P4) — agents-deck client

agents-deck firmware for the **Guition JC8012P4A1** 10.1" panel (ESP32-P4 + ESP32-C6, 1280×800 MIPI-DSI JD9365, GSL3680 touch). This is the first ESP32-P4 target in `agents-deck`.

It shows the 4×4 deck (16 tiles, landscape `1280×800`) with a detail card and prompt buttons, using LVGL 9.

## Hardware

Pinout, display timing and the partition table come from the board maker's examples and were checked on a real board. The GSL3680 touch driver and its firmware blob come from Espressif's `ESP32_Display_Panel` (Apache-2.0; see the file headers).

Board summary:
- ESP32-P4, before revision 3 (`CONFIG_ESP32P4_SELECTS_REV_LESS_V3`); a board with a revision 3 chip needs a different build
- 16 MB flash, 32 MB PSRAM (hex, 200 MHz)
- JD9365 MIPI-DSI 800×1280 portrait (2 lanes)
- GSL3680 touch (I2C 0x40, SDA=7 SCL=8 RST=22 INT=21)
- Backlight GPIO23, LCD reset GPIO27, MIPI DSI PHY LDO channel 3 @ 2.5V

## Ports (important)

The board has three USB-C ports on the rear box:
- **USB Full Speed (top)**: native ESP32-P4 **USB Serial/JTAG**, enumerated on the Mac as `303a:1001` (`/dev/cu.usbmodem…`). **This is the Deck Link port** (`agentctl link add/check`) and also works for flashing.
- **USB High Speed (middle)**: power only in this firmware; not used.
- **USB-UART (bottom, CH340)**: UART console logs, also works for flashing.

Deck Link uses the native USB Serial/JTAG CDC byte pipe (the same transport as `firmware/devices/t4s3-panel`). Console logs stay on the bottom USB-UART, so they never corrupt the Deck Link framing. Do not enable the USB-Serial-JTAG console as well.

## Build (native ESP-IDF)

Requires ESP-IDF v5.3+ (tested with ESP-IDF 6.1.1) with ESP32-P4 support.

```sh
# from this folder
source <path-to-esp-idf>/export.sh
idf.py set-target esp32p4
idf.py build
```

Flash (use the native USB-OTG port when connected there; adjust port):

```sh
idf.py -p /dev/cu.usbmodemXXXX flash monitor
```

If flashing fails on a stuck board: hold **BOOT**, press **RST**, release BOOT, then flash again.

## Hardware check

Checked on a real board: it enumerates on the top USB-C as native USB Serial/JTAG CDC (`303a:1001`),
flashes over that port, and `agentctl link check` passes:

```
hello: board_id "AA:BB:CC:DD:EE:FF", type "guition-jc8012p4a1", firmware "0.1.0", display width:1280 height:800 color:true, inputs [INPUT_TOUCH], max_frame 4096
ok   protocol 1
ok   board_id set
ok   type and firmware set
ok   subscribe: slots 1+16, fields 1111
ok   board says Hello
ok   board subscribes once approved
ok   board answers pings (29 pongs)
ok   board recovers from garbage on the line
all checks passed
```

`board_id` comes from the factory-burned base MAC (`ESP_MAC_EFUSE_FACTORY`).

Manual check commands:

```sh
agentctl link ports
agentctl link add /dev/cu.usbmodemXXXX
agentctl link check /dev/cu.usbmodemXXXX --seconds 30
# if auto-approve USB is off:
agentctl devices approve guition-jc8012p4a1-<id>
agentctl devices scope guition-jc8012p4a1-<id> act
```

## Optional Wi-Fi Transport (ESP32-C6 + TLS 1.3)

The firmware includes `p4_net_link` (ESP-Hosted over the onboard ESP32-C6 via SDIO @ 40 MHz, mDNS `.local` discovery, and TLS 1.3 client authentication). Provision Wi-Fi credentials and pair once while connected via the top USB-C port (`agentctl serve` running):

```sh
agentctl link wifi guition-jc8012p4a1-<id> --ssid "<YOUR_SSID>" --password "<YOUR_PASSWORD>"
agentctl link pair guition-jc8012p4a1-<id>
```

Credentials and the issued device certificate are stored in NVS (`decklink` namespace), so subsequent boots can connect over Wi-Fi without USB. On boot, `p4_net_link` checks the onboard ESP32-C6 coprocessor firmware and automatically updates it to `3.1.0` over SDIO if an older version is installed.

## Repo/CI note

This device is a native ESP-IDF CMake project (not PlatformIO) because the target is ESP32-P4 with MIPI-DSI/LVGL/PPA requirements. CI builds it in the `firmware-p4` job (`.github/workflows/ci.yml`, ESP-IDF 6.1.1 image); the PlatformIO job skips folders without a `platformio.ini`.

## Protocol/behavior references (must stay aligned)

- `firmware/deck-link/` (C core used by this firmware)
- `docs/link/protocol.md`
- `docs/link/new-device.md`
- `firmware/panel-core/src/attention.h` (Needs you / slot placement semantics)
- `firmware/panel-core/src/deck_cmd.h` (scope/command rules)
- `firmware/panel-core/src/view.h` (status/pose mapping)
