# waveshare-rp2350-amoled-18: the deck on the RP2350 1.8″ AMOLED

The deck on a [Waveshare RP2350-Touch-AMOLED-1.8](https://www.waveshare.com/rp2350-touch-amoled-1.8.htm)
(368×448 AMOLED, touch), over USB with [Deck Link](../../../docs/link/protocol.md).

It's the same screen as the [ESP32-S3 1.8″ board](../waveshare-touch-amoled-18) with a Raspberry Pi
RP2350 in place of the ESP32-S3, and it runs the same UI: 2×2 tiles in a scrolling list, the card,
prompts, **Needs you**, and the board's own panel you pull down from the top. That board's README
shows every screen and gesture. Here is what's different.

- **USB only.** The board has no radio, so there's no Wi-Fi and no Bluetooth. It works while it's
  plugged into the computer running the deck.
- **16 agents.** The RP2350 has 520 KB of RAM and no PSRAM. One frame of the screen takes 330 KB, so
  the board keeps the 16 agents in the deck's first 16 slots (one page of the deck). Agents beyond
  those aren't shown on it, and the header's counts leave them out.
- **Sliding.** The ESP32 board slides the drawer and the pages between two saved pictures. There's no
  room for those here, so each frame is drawn in full. The slides work the same but may look less
  smooth.
- **BOOT** is the BOOTSEL button. It does what BOOT does on the ESP32 board: it switches between the
  list and Needs you, goes back, and closes the panel.
- **Not in the app's installer yet.** Settings, Boards and the web flasher only install ESP32
  firmware, and releases don't include this board. Build and flash it yourself (below). Firmware
  updates also come from here, since updates over the air need Wi-Fi.

**Status:** it builds, but it hasn't been run on the hardware yet. The display driver, the init
sequences and the pins follow Waveshare's own demo for this board. If the screen stays dark or
looks wrong, see [Bring-up](#bring-up).

## Connect it

```sh
pio run -d firmware/devices/waveshare-rp2350-amoled-18 -t upload
agentctl link add /dev/cu.usbmodem<…>
agentctl devices approve waveshare-rp2350-amoled-18-<id>      # only with `agentctl devices auto-approve usb off`
agentctl devices scope waveshare-rp2350-amoled-18-<id> act    # answer, focus, interrupt; admin to stop
```

If `-t upload` can't find the board (a new board, or a firmware that crashed), hold BOOT while you
plug it in. It shows up as a drive called `RP2350`; copy
`firmware/devices/waveshare-rp2350-amoled-18/.pio/build/waveshare-rp2350-amoled-18/firmware.uf2` onto
it, and the board restarts with the new firmware.

In Settings, Boards the port shows up as an unknown USB device (the Pico's USB id, `2e8a`). Adding it
there or with `agentctl link add` works as for any board. The board's name ends in the last six
characters of the RP2350's flash ID, which stays the same across reflashing.

It subscribes to every agent with all fields and keeps 16. The Hello says: display 368×448 colour,
inputs TOUCH and BUTTON.

## Build

| env | what |
|---|---|
| `waveshare-rp2350-amoled-18` | the firmware ([arduino-pico](https://github.com/earlephilhower/arduino-pico), PlatformIO's `raspberrypi` platform) |
| `debug` | the same with one-line notes on the USB port: the panel revision found, frame time, Deck Link counters, free heap |

Build flags you can add:

| flag | what |
|---|---|
| `-DAMOLED_REV=1` or `2` | force the board revision instead of telling it from the touch controller |
| `-DLCD_PIO_CLKDIV=1` | the panel's clock at 75 MHz, as in Waveshare's demo; the default (2) is 37.5 MHz |

## Bring-up

Build the `debug` env, flash it, and read the port (`pio device monitor`) before adding it to the
deck. The first line says which touch controller and panel revision it found. Then:

- **Dark screen, touch found:** try the other revision (`-DAMOLED_REV=1` or `2`). If that doesn't
  help, try a slower clock (`-DLCD_PIO_CLKDIV=4`).
- **Picture shifted sideways by a few pixels:** the revision is wrong (only the CO5300 starts 16
  columns in).
- **No touch found (0x00):** the touch reset pin or I²C pins differ on your board; compare them with
  the table below.

## Hardware

Pins and addresses are from Waveshare's Arduino demo for this board (`DEV_Config.h`, `qspi_pio.h`):

| part | pins |
|---|---|
| AMOLED (QSPI, PIO) | CS 9, SCK 10, D0–D3 11 12 13 14; reset 15, panel supply 17 |
| I²C (`Wire1`) | SDA 6, SCL 7: touch 0x38 (FT3168) or 0x15 (CST820), QMI8658 0x6B or 0x6A |
| touch | reset 5 (its interrupt on 4 isn't used: the firmware polls) |
| BOOT | BOOTSEL |

Two revisions: V1 has an SH8601 panel with FT3168 touch, V2 a CO5300 panel with CST820 touch and a
16-column offset. The firmware tells them apart by the touch controller's address, as the ESP32
board's firmware does, and uses Waveshare's init sequence for each. The PMU (AXP2101), RTC, audio
and microSD stay as they are at power-on.

The motion sensor is read every 2 ms on the RP2350's second core, so a knock isn't missed while a
frame is drawn (the magic trick, a shake on a card). It shares the I²C bus with the touch through a
lock.

## Code

`src/main.cpp` is only the board, and `src/amoled_qspi.h` is the display driver: one PIO program
sends both the panel's one-line commands (each bit spread over a nibble) and its four-line pixels,
fed by DMA. The layout, the touch UI and Deck Link are shared with the other panels in
[`firmware/panel-core`](../../panel-core) (`layout_square.h`, `specAmoled18()`, `grid_app.h`).
