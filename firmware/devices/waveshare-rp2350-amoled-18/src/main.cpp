// agents deck on the Waveshare RP2350-Touch-AMOLED-1.8: the same 368 x 448
// AMOLED and the same UI as the ESP32-S3 board (waveshare-touch-amoled-18),
// on an RP2350 over USB.
//
// This file is the board: the panel on QSPI (a PIO state machine and DMA,
// amoled_qspi.h), the touch and the motion sensor on I2C, and BOOTSEL as the
// BOOT button. Everything else (Deck Link, the fleet, the layout, the touch
// UI) is panel-core's grid_app.h, as on the ESP32 boards.
//
// The board comes in two revisions (Waveshare's Board_Config.h): V1 has an
// SH8601 panel and FT3168 touch, V2 a CO5300 panel and CST820 touch. The
// firmware tells them apart by the touch controller's address, as the ESP32
// board's firmware does; -DAMOLED_REV=1 or 2 forces one.
//
// Pins, init sequences and addresses are from Waveshare's Arduino demo for this
// board (github.com/waveshareteam/RP2350-Touch-AMOLED-1.8, examples/Arduino).
//
// No PSRAM: the frame (330 KB) and the fleet live in the RP2350's 520 KB of
// SRAM, so the board keeps 16 agents (one page of the deck) and skips the
// pictures the drawer and the pages slide between (every frame is drawn).
#include <Arduino.h>
#include <Wire.h>
#include <pico/mutex.h>

#include <atomic>

#include "amoled_qspi.h"
#include "grid_app.h"
#include "layout_square.h"

#define FW_VERSION "0.1.0"

// ---------------------------------------------------------------- pins
constexpr uint PIN_QSPI_CS = 9, PIN_QSPI_SCK = 10, PIN_QSPI_D0 = 11;   // D1-D3 on 12, 13, 14
constexpr uint PIN_LCD_RST = 15, PIN_LCD_PWR = 17;
constexpr uint PIN_SDA = 6, PIN_SCL = 7;                               // Wire1 (I2C1)
constexpr uint PIN_TP_RST = 5;
constexpr uint8_t ADDR_FT3168 = 0x38, ADDR_CST820 = 0x15;
constexpr int W = 368, H = 448;

// The PIO clock divider: the panel's clock is 150 MHz / div / 2. 2 gives
// 37.5 MHz, close to the ESP32 board's 40 MHz (a frame in about 18 ms).
// Waveshare's demo runs at 1 (75 MHz).
#ifndef LCD_PIO_CLKDIV
#define LCD_PIO_CLKDIV 2.0f
#endif
#ifndef AMOLED_REV
#define AMOLED_REV 0   // 0: from the touch controller
#endif

static int rev = 0;                // 1: SH8601 + FT3168, 2: CO5300 + CST820
static uint16_t colOffset = 0;     // the CO5300 starts 16 columns in
static uint8_t touchAddr = 0;
static bool shown = false;

// Touch (core 0) and the motion sensor (core 1) share I2C1.
static mutex_t i2c;

// ---------------------------------------------------------------- I2C
static bool i2cPresent(uint8_t addr) {
  Wire1.beginTransmission(addr);
  return Wire1.endTransmission() == 0;
}

static bool i2cWrite(uint8_t addr, uint8_t reg, uint8_t v) {
  Wire1.beginTransmission(addr);
  Wire1.write(reg);
  Wire1.write(v);
  return Wire1.endTransmission() == 0;
}

static bool i2cRead(uint8_t addr, uint8_t reg, uint8_t* b, uint8_t n) {
  Wire1.beginTransmission(addr);
  Wire1.write(reg);
  if (Wire1.endTransmission(false) != 0 || Wire1.requestFrom(addr, n) != n) return false;
  for (uint8_t i = 0; i < n; i++) b[i] = (uint8_t)Wire1.read();
  return true;
}

// ---------------------------------------------------------------- motion sensor
// The QMI8658 (0x6B, or 0x6A): the accelerometer alone, at +-8 g and 500
// samples a second, read every 2 ms on the second core into a ring the loop
// drains (a knock lasts a few ms: read between frames, it is missed), for the
// tricks in fun_motion.h. The same setup as the ESP32 board.
static uint8_t qmiAddr = 0;
static std::atomic<bool> imuOn{false};

static bool imuInit() {
  for (uint8_t a : {(uint8_t)0x6B, (uint8_t)0x6A}) {
    uint8_t id = 0;
    if (!i2cRead(a, 0x00, &id, 1) || id != 0x05) continue;
    qmiAddr = a;
    // CTRL1 address auto-increment, little endian; CTRL2 +-8 g at 500 Hz; CTRL7 accelerometer on.
    const bool ok = i2cWrite(a, 0x02, 0x40) && i2cWrite(a, 0x03, 0x24) && i2cWrite(a, 0x08, 0x01);
    PANEL_LOG("rp2350-amoled18: QMI8658 at 0x%02X %s", a, ok ? "on" : "FAILED");
    return ok;
  }
  PANEL_LOG("rp2350-amoled18: no motion sensor");
  return false;
}

// One sample in g (4096 per g at +-8 g).
static bool imuRead(float& x, float& y, float& z) {
  uint8_t b[6];
  mutex_enter_blocking(&i2c);
  const bool ok = i2cRead(qmiAddr, 0x35, b, 6);
  mutex_exit(&i2c);
  if (!ok) return false;
  x = (int16_t)(b[0] | b[1] << 8) / 4096.f;
  y = (int16_t)(b[2] | b[3] << 8) / 4096.f;
  z = (int16_t)(b[4] | b[5] << 8) / 4096.f;
  return true;
}

// The ring: core 1 writes at head, the loop reads at tail (one writer, one reader).
struct ImuSample {
  float x, y, z;
  uint32_t ms;
};
static ImuSample imuRing[64];
static std::atomic<uint32_t> imuHead{0}, imuTail{0};

static bool imuNext(float& x, float& y, float& z, uint32_t& ms) {
  const uint32_t t = imuTail.load(std::memory_order_relaxed);
  if (t == imuHead.load(std::memory_order_acquire)) return false;
  const ImuSample& s = imuRing[t % 64];
  x = s.x;
  y = s.y;
  z = s.z;
  ms = s.ms;
  imuTail.store(t + 1, std::memory_order_release);
  return true;
}

// Core 1 (arduino-pico runs setup1/loop1 there): a sample every 2 ms.
void setup1() {}

void loop1() {
  if (!imuOn.load(std::memory_order_acquire)) {
    delay(20);
    return;
  }
  static uint32_t due = micros();
  const int32_t wait = (int32_t)(due - micros());
  if (wait > 0) delayMicroseconds((uint32_t)wait);
  due += 2000;
  if ((int32_t)(micros() - due) > 20000) due = micros();   // far behind (paused): start again from now
  ImuSample s;
  if (!imuRead(s.x, s.y, s.z)) return;
  s.ms = millis();
  const uint32_t h = imuHead.load(std::memory_order_relaxed);
  if (h - imuTail.load(std::memory_order_acquire) >= 64) return;   // full: the loop is busy, drop it
  imuRing[h % 64] = s;
  imuHead.store(h + 1, std::memory_order_release);
}

// ---------------------------------------------------------------- touch
// FT3168 and CST820 share the report layout from register 0x02: count, then X
// and Y as 12-bit big-endian, in frame pixels.
static bool touchRead(int& x, int& y) {
  static bool lastDown = false;
  static int lastX = 0, lastY = 0;
  static uint32_t lastPoll = 0;
  if (!touchAddr) return false;
  if (millis() - lastPoll < 15) {
    x = lastX;
    y = lastY;
    return lastDown;
  }
  lastPoll = millis();
  uint8_t d[5];
  mutex_enter_blocking(&i2c);
  const bool ok = i2cRead(touchAddr, 0x02, d, 5);
  mutex_exit(&i2c);
  if (!ok) {
    lastDown = false;
    return false;
  }
  const int n = d[0] & 0x0F;
  if (n > 0) {
    lastX = (d[1] & 0x0F) << 8 | d[2];
    lastY = (d[3] & 0x0F) << 8 | d[4];
  }
  lastDown = n > 0;
  x = lastX;
  y = lastY;
  return lastDown;
}

static void touchInit() {
  gpio_init(PIN_TP_RST);
  gpio_set_dir(PIN_TP_RST, GPIO_OUT);
  gpio_put(PIN_TP_RST, 1);
  delay(20);
  gpio_put(PIN_TP_RST, 0);
  delay(20);
  gpio_put(PIN_TP_RST, 1);
  delay(50);
  touchAddr = i2cPresent(ADDR_CST820) ? ADDR_CST820 : i2cPresent(ADDR_FT3168) ? ADDR_FT3168 : 0;
  // The CST820 sleeps (and stops answering) when nobody touches it unless told not to.
  if (touchAddr == ADDR_CST820) i2cWrite(ADDR_CST820, 0xFE, 0xFF);
}

// ---------------------------------------------------------------- the panel
static void panelInit() {
  using amoled_qspi::command;
  gpio_init(PIN_LCD_PWR);
  gpio_set_dir(PIN_LCD_PWR, GPIO_OUT);
  gpio_put(PIN_LCD_PWR, 1);
  gpio_init(PIN_LCD_RST);
  gpio_set_dir(PIN_LCD_RST, GPIO_OUT);
  gpio_put(PIN_LCD_RST, 1);
  delay(50);
  gpio_put(PIN_LCD_RST, 0);
  delay(50);
  gpio_put(PIN_LCD_RST, 1);
  delay(300);

  command(0x11);                    // sleep out
  delay(120);
  if (rev == 1) {                   // SH8601
    command(0x44, {0x01, 0xC5});    // tear scanline
    command(0x35, {0x00});          // tear on
    command(0x3A, {0x55});          // RGB565
    command(0xC4, {0x80});          // SPI mode control
    command(0x53, {0x20});          // brightness control on
    command(0x51, {0x00});          // dark until the first frame
    command(0x29);                  // display on
    delay(10);
  } else {                          // CO5300
    command(0xC4, {0x80});
    command(0x44, {0x01, 0xD7});
    command(0x35, {0x00});
    command(0x53, {0x20});
    delay(10);
    command(0x51, {0x00});
    command(0x20);                  // inversion off
    command(0x36, {0x00});          // memory order
    command(0x3A, {0x05});          // RGB565
    command(0x29);
    delay(10);
  }
  // Black, so the first frame doesn't come up over what the panel's memory held.
  amoled_qspi::window(colOffset, 0, colOffset + W - 1, H - 1);
  amoled_qspi::fill(0, (size_t)W * H);
}

// ---------------------------------------------------------------- the board
static bool boardBegin() {
  mutex_init(&i2c);
  Wire1.setSDA(PIN_SDA);
  Wire1.setSCL(PIN_SCL);
  Wire1.setClock(400000);
  Wire1.begin();
  touchInit();
  rev = AMOLED_REV ? AMOLED_REV : touchAddr == ADDR_FT3168 ? 1 : 2;
  colOffset = rev == 2 ? 16 : 0;
  shown = amoled_qspi::begin(PIN_QSPI_CS, PIN_QSPI_SCK, PIN_QSPI_D0, LCD_PIO_CLKDIV);
  if (shown) panelInit();
  if (imuInit()) imuOn.store(true, std::memory_order_release);
  PANEL_LOG("rp2350-amoled18: touch 0x%02X, revision V%d (%s), col offset %u, display %s", touchAddr, rev,
            rev == 1 ? "SH8601" : "CO5300", colOffset, shown ? "ok" : "FAILED (no free PIO or DMA)");
  return shown;
}

// A whole frame (the canvas draws it big-endian: frameSwapped).
static void push(const uint16_t* frame) {
  if (!shown) return;
  amoled_qspi::window(colOffset, 0, colOffset + W - 1, H - 1);
  amoled_qspi::pixels(frame, (size_t)W * H);
}

static void brightness(uint8_t level) {
  if (shown) amoled_qspi::command(0x51, {level});
}

// BOOT is the RP2350's BOOTSEL, read through the flash's chip select (which
// pauses the other core for a moment): every 20 ms is plenty for a button.
static bool bootDown() {
  static bool down = false;
  static uint32_t at = 0;
  if (millis() - at >= 20) {
    at = millis();
    down = BOOTSEL;
  }
  return down;
}

void setup() {
  static SquareSpec spec = specAmoled18();
  spec.imu = true;                  // the QMI8658: the drawer's magic trick, a shake on a card
  static const SquarePanel layout(spec);
  GridBoard b{};
  b.type = "waveshare-rp2350-amoled-18";
  b.layout = &layout;
  b.begin = boardBegin;
  b.push = push;
  b.frameSwapped = [] { return true; };
  b.touch = touchRead;
  b.accel = imuNext;
  b.brightness = brightness;
  b.bootPin = -1;
  b.bootDown = bootDown;
  b.brightActive = 255;
  b.brightIdle = 40;                // an AMOLED dims well, and black pixels cost nothing
  gridAppSetup(b, FW_VERSION);
}

void loop() { gridAppLoop(); }
