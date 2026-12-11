# waveshare-p4-touch-lcd-4b

The agents deck on a Waveshare ESP32-P4-WIFI6-Touch-LCD-4B: a 720×720 touch
screen with a 4×4 grid, agent cards, prompts and the shared Needs you page.
Connect through the board's USB TO UART connector or through the onboard
ESP32-C6's Wi-Fi. No extra wiring is required.

<img src="docs/home.png" width="360" alt="The 720×720 deck grid rendered with the sample fleet">

The preview uses the repository's sample fleet; it is a host render, not a
photograph of the board.

This is separate from `waveshare-touch-lcd-4`, which is an ESP32-S3 board with
a 480×480 RGB screen. Do not flash that board's image here.

## Hardware

- ESP32-P4 **rev3.x**, 32 MB flash and 32 MB PSRAM. This build does not support
  pre-v3 silicon; check the chip revision with `esptool --port PORT chip-id`.
- Two-lane MIPI DSI display: the firmware identifies ST7703 or JD9365DA before
  choosing its initialization and timing. An unrecognized panel leaves the
  display off; Deck Link can still report the board over UART.
- GT911 touch: I²C SDA 7, SCL 8; probes addresses `0x5d` and `0x14`, with no
  interrupt or reset pin driven. Touch input is polled.
- LCD reset GPIO27; inverted backlight PWM GPIO26. GPIO33 is not connected.
- BOOT GPIO35; UART0 TX 37, RX 38 through the CH343P USB bridge.
- C6 SDIO: CLK 18, CMD 19, D0–D3 14–17, reset 54.

The P4's base MAC is the board identity, so replacing the C6 firmware does not
change its Deck Link identity. This firmware does not replace the C6 image.
Bluetooth, camera, audio, Ethernet and MicroSD are not enabled.

## Build and flash

In Windows PowerShell, enable UTF-8 for Python before building or uploading.
This prevents esptool's progress output from failing on a legacy console encoding:

```powershell
$env:PYTHONUTF8 = '1'
$env:PYTHONIOENCODING = 'utf-8'
```

Install PlatformIO Core 6.1.19 and use the USB **TO UART** connector. The USB OTG connector
does not carry this firmware's Deck Link stream. On Windows use the board's
`COM` port; on other systems use its serial-device path.

```sh
pio pkg install -d firmware/devices/waveshare-p4-touch-lcd-4b
pio pkg install --global --tool platformio/tool-scons@4.40801.0 --storage-dir firmware/devices/waveshare-p4-touch-lcd-4b/.pio/core/packages
pio run -d firmware/devices/waveshare-p4-touch-lcd-4b
pio run -d firmware/devices/waveshare-p4-touch-lcd-4b -t upload --upload-port PORT
```

PlatformIO Core 6.2.0 selects a different SCons version from this platform;
the framework rebuild can fail with `SCons.Tool.FortranCommon` missing. Use
Core 6.1.19 with the full `platformio/tool-scons@4.40801.0` package in
`.pio/core/packages`. This is a build-tool issue, not a board failure.

The pinned pioarduino platform uses Arduino-ESP32 3.3.11. Its first build
downloads the toolchain and rebuilds the framework with TLS 1.3 enabled.
The `wireless_compat` component pins ESP-Hosted 2.12.11 and Wi-Fi Remote 1.6.3
to match the SDK headers; the build script seeds the remaining dependencies
from the SDK lockfile. Keep these together when changing the platform version.
It keeps its PlatformIO home in `.pio/core`; use a checkout path without spaces
(ESP-IDF requires this). Two 14 MB application
slots allow panel-core's authenticated Wi-Fi updates and rollback.

If an upload cannot connect, hold BOOT, press RESET, release BOOT and retry.
Serial monitoring must leave DTR and RTS deasserted; both are set to zero
in `platformio.ini`. `-e debug` adds display, touch and network diagnostics
between Deck Link frames. Stop the monitor before opening the port from the deck.

## Connect to the deck

Before registering the port, run the protocol check with the daemon stopped
or with the port unregistered:

```sh
agentctl link check PORT --seconds 30
agentctl link add PORT
```

The board subscribes to all fields and keeps up to 64 agents in PSRAM.
New boards on a registered USB port are normally approved with scope `act`.
With automatic approval disabled, approve the name displayed by the panel:

```sh
agentctl devices approve DEVICE
agentctl devices scope DEVICE act
```

`act` permits prompt answers, focus and interrupt. Stop, resume and remove
require `admin`, granted explicitly by the owner.

## Wi-Fi

On an approved USB connection the board generates its own key and pairs for a
device certificate. Set the network through the deck:

```sh
agentctl link wifi DEVICE --ssid NETWORK
```

The CLI asks for the network password. No credentials belong in the firmware
or source tree. The board reports the join result to the deck, stores the
settings in NVS and uses Wi-Fi when USB is no longer carrying a session.
All network communication uses the shared TLS 1.3 transport and device
certificate validation. Reconnecting USB takes priority.

The P4 and C6 Hosted firmware must be compatible. If the SDIO link fails,
inspect the debug output before changing the C6 firmware. See the manufacturer's
[compatibility notes](https://github.com/waveshareteam/ESP32-P4-WIFI6-Touch-LCD-4B/blob/642bb78010b6a5782d3ee88fefcb08206391db9e/docs/p4-c6-hosted-wifi.md).

If association succeeds but the deck cannot be reached on a computer with
several adapters, set preferred `deviceHosts` in the deck's local configuration,
restart it and pair again over USB. See [connection addresses](../../../docs/protocol.md).
Update an explicit IP address when the computer changes networks or DHCP addresses.

## Validation

On ESP32-P4 silicon revision 3.2, the release and debug builds pass. The board
identifies its JD9365DA panel and GT911 touch controller and starts scanout.
`agentctl link check` passes all checks: Hello, subscription, pings and recovery
after garbage on the serial line. USB pairing also issues a Wi-Fi certificate.

The release uses 89,952 bytes of static RAM and 1,668,144 bytes of flash
(the application slot is 14 MB); framebuffers and the fleet use PSRAM.

The pinned wireless components pass station scanning, WPA2-Personal association,
DHCP and a TLS 1.3 Deck Link session carrying the real fleet. Reopening USB takes
over the session and turns Wi-Fi off. The factory C6 image was retained; its
version query times out, so its exact firmware version remains unidentified.
Physical touch also passes: the user opened a test question, selected Option B
and sent it. The board's answer was accepted with status 204, and the demo agent
changed from waiting to running; the user confirmed that transition on screen.
Bidirectional dashboard synchronization also passes with demo agents: a board
answer was accepted with status 204 and the web page removed its waiting state;
a browser answer was separately audited as `web` with status 204, and the user
confirmed the board changed to running. The browser showed `Web answer received`.
The tests used demo agents. Codex app sessions remain read-only. Long-duration
traffic and Wi-Fi firmware updates have not been validated on this board.

The Deck Link C host tests and API/protocol parity checks pass on Windows. The local
layout test (`bash firmware/devices/waveshare-p4-touch-lcd-4b/tests/run.sh`, from
the repository root) checks every screen at all scopes and link states against
frame guards, and opens all sixteen tiles through their touch targets.

The repository-wide Go tests also encounter existing Windows path and Unix file
permission failures. `go vet ./...` passes. Remaining hardware checks include
answers to a controllable real agent, long-duration operation and authenticated
Wi-Fi firmware updates.
