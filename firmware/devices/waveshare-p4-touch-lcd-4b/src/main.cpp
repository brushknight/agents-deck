#include <Arduino.h>
#include <WiFi.h>
#include <Wire.h>
#include <esp_lcd_mipi_dsi.h>
#include <esp_lcd_panel_ops.h>
#include <esp_ldo_regulator.h>
#include <esp_mac.h>
#include <freertos/semphr.h>
#include "grid_app.h"
#include "layout.h"
#include "lcd_panel_probe.h"
#include "panel_init.h"

#if !DECK_LINK_HAS_TLS13
#error "This board requires TLS 1.3 and certificate pairing; rebuild with custom_sdkconfig."
#endif
#if !CONFIG_ESP_HOSTED_ENABLED
#error "Enable the ESP32-C6 SDIO hosted Wi-Fi transport."
#endif

namespace {
constexpr int W = 720, H = 720;
constexpr int kBacklight = 26, kReset = 27, kBoot = 35;
esp_ldo_channel_handle_t phyPower = nullptr;
esp_lcd_dsi_bus_handle_t dsi = nullptr;
esp_lcd_panel_io_handle_t io = nullptr;
esp_lcd_panel_handle_t panel = nullptr;
uint16_t* displayFrames[2] = {};
unsigned backFrame = 1;
SemaphoreHandle_t vsync = nullptr;
bool displayReady = false;
uint8_t touchAddress = 0;
bool touchDown = false;
int touchX = 0, touchY = 0;
bool backlightReady = false;
char boardId[18];

bool touchReg(uint16_t reg, uint8_t* data, size_t len) {
  Wire.beginTransmission(touchAddress);
  Wire.write(reg >> 8);
  Wire.write(reg & 255);
  if (Wire.endTransmission(false) != 0) return false;
  if (Wire.requestFrom(touchAddress, len) != len) return false;
  for (size_t i = 0; i < len; ++i) data[i] = Wire.read();
  return true;
}

bool touchRead(int& x, int& y) {
  if (!touchAddress) return false;
  uint8_t status;
  if (!touchReg(0x814e, &status, 1)) { touchDown = false; return false; }
  if (status & 0x80) {
    uint8_t point[8];
    touchDown = (status & 15) > 0 && (status & 15) <= 5 && touchReg(0x8150, point, sizeof point);
    if (touchDown) {
      touchX = point[0] | (point[1] << 8);
      touchY = point[2] | (point[3] << 8);
      touchDown = touchX < W && touchY < H;
    }
    Wire.beginTransmission(touchAddress);
    Wire.write(0x81); Wire.write(0x4e); Wire.write(0);
    if (Wire.endTransmission() != 0) touchDown = false;
  }
  x = touchX; y = touchY;
  return touchDown;
}

void brightness(uint8_t level) {
  if (backlightReady) ledcWrite(kBacklight, displayReady ? level : 0);
}

void displayCleanup() {
  displayReady = false;
  if (panel) { esp_lcd_panel_del(panel); panel = nullptr; }
  if (vsync) { vSemaphoreDelete(vsync); vsync = nullptr; }
  if (io) { esp_lcd_panel_io_del(io); io = nullptr; }
  if (dsi) { esp_lcd_del_dsi_bus(dsi); dsi = nullptr; }
  if (phyPower) { esp_ldo_release_channel(phyPower); phyPower = nullptr; }
}

bool IRAM_ATTR onVsync(esp_lcd_panel_handle_t, esp_lcd_dpi_panel_event_data_t*, void* user) {
  BaseType_t woke = pdFALSE;
  xSemaphoreGiveFromISR(static_cast<SemaphoreHandle_t>(user), &woke);
  return woke == pdTRUE;
}

bool displayBegin() {
  esp_ldo_channel_config_t power{};
  power.chan_id = 3; power.voltage_mv = 2500;
  if (esp_ldo_acquire_channel(&power, &phyPower) != ESP_OK) return false;
  esp_lcd_dsi_bus_config_t bus{};
  bus.bus_id = 0; bus.num_data_lanes = 2; bus.lane_bit_rate_mbps = 480;
  // Zero selects the clock appropriate for this silicon revision.
  if (esp_lcd_new_dsi_bus(&bus, &dsi) != ESP_OK) return false;
  esp_lcd_dbi_io_config_t dbi{};
  dbi.lcd_cmd_bits = 8; dbi.lcd_param_bits = 8;
  if (esp_lcd_new_panel_io_dbi(dsi, &dbi, &io) != ESP_OK) return false;
  pinMode(kReset, OUTPUT);
  digitalWrite(kReset, HIGH); delay(5);
  digitalWrite(kReset, LOW); delay(10);
  digitalWrite(kReset, HIGH); delay(120);
  waveshare_lcd_panel_kind_t kind;
  if (waveshare_lcd_panel_probe(io, &kind) != ESP_OK) return false;
  const bool jd = kind == WAVESHARE_LCD_PANEL_JD9365;
  PANEL_LOG("panel: %s", jd ? "JD9365" : "ST7703");
  esp_lcd_dpi_panel_config_t dpi{};
  dpi.dpi_clk_src = MIPI_DSI_DPI_CLK_SRC_DEFAULT;
  dpi.dpi_clock_freq_mhz = jd ? 240.f / 7.f : 38.f;
  dpi.pixel_format = LCD_COLOR_PIXEL_FORMAT_RGB565;
  dpi.num_fbs = 2;
  dpi.video_timing.h_size = W; dpi.video_timing.v_size = H;
  dpi.video_timing.hsync_pulse_width = jd ? 24 : 20;
  dpi.video_timing.hsync_back_porch = jd ? 30 : 50;
  dpi.video_timing.hsync_front_porch = jd ? 30 : 50;
  dpi.video_timing.vsync_pulse_width = jd ? 2 : 4;
  dpi.video_timing.vsync_back_porch = jd ? 16 : 20;
  dpi.video_timing.vsync_front_porch = jd ? 12 : 20;
  // Copy into the inactive frame, then switch the scanout at VSYNC.
  dpi.flags.use_dma2d = false;
  if (esp_lcd_new_panel_dpi(dsi, &dpi, &panel) != ESP_OK) return false;
  void* first = nullptr;
  void* second = nullptr;
  if (esp_lcd_dpi_panel_get_frame_buffer(panel, 2, &first, &second) != ESP_OK) return false;
  displayFrames[0] = static_cast<uint16_t*>(first);
  displayFrames[1] = static_cast<uint16_t*>(second);
  vsync = xSemaphoreCreateBinary();
  if (!vsync) return false;
  esp_lcd_dpi_panel_event_callbacks_t events{};
  events.on_vsync = onVsync;
  if (esp_lcd_dpi_panel_register_event_callbacks(panel, &events, vsync) != ESP_OK) return false;
  if (panel_send_init(io, jd) != ESP_OK) return false;
  displayReady = esp_lcd_panel_init(panel) == ESP_OK;
  return displayReady;
}

bool boardBegin() {
  backlightReady = ledcAttach(kBacklight, 5000, 8) && ledcOutputInvert(kBacklight, true);
  brightness(0);
  Wire.begin(7, 8, 400000);
  // INT is only a test point; preserve the GT911's power-on address selection.
  for (uint8_t address : {uint8_t(0x5d), uint8_t(0x14)}) {
    touchAddress = address;
    uint8_t product[4];
    if (touchReg(0x8140, product, sizeof product) && memcmp(product, "911", 3) == 0) break;
    touchAddress = 0;
  }
  PANEL_LOG("touch: %s", touchAddress ? "GT911" : "not found");
  if (!displayBegin()) { displayCleanup(); return false; }
  return true;
}

void present() {
  xSemaphoreTake(vsync, 0);
  if (esp_lcd_panel_draw_bitmap(panel, 0, 0, W, H, displayFrames[backFrame]) != ESP_OK ||
      xSemaphoreTake(vsync, pdMS_TO_TICKS(100)) != pdTRUE ||
      xSemaphoreTake(vsync, pdMS_TO_TICKS(100)) != pdTRUE) {
    // Stop submitting frames if scanout stopped; retain the UART link.
    displayReady = false;
    brightness(0);
    PANEL_LOG("panel: refresh stopped");
    return;
  }
  backFrame ^= 1;
}

void push(const uint16_t* frame) {
  if (!displayReady) return;
  memcpy(displayFrames[backFrame], frame, size_t(W) * H * 2);
  present();
}

void pushRows(const uint16_t* const* rows) {
  if (!displayReady) return;
  for (int y = 0; y < H; ++y) memcpy(displayFrames[backFrame] + y * W, rows[y], W * 2);
  present();
}
} // namespace

void setup() {
  // Use the P4's base MAC: its identity does not depend on C6 firmware or Wi-Fi.
  uint8_t mac[6];
  ESP_ERROR_CHECK(esp_efuse_mac_get_default(mac));
  snprintf(boardId, sizeof boardId, "%02X:%02X:%02X:%02X:%02X:%02X",
           mac[0], mac[1], mac[2], mac[3], mac[4], mac[5]);
  Serial.setPins(38, 37);
  WiFi.setPins(18, 19, 14, 15, 16, 17, 54);
  static const BigPanel layout(specP4());
  GridBoard b{};
  b.type = "waveshare-p4-touch-lcd-4b";
  b.layout = &layout;
  b.begin = boardBegin;
  b.push = push;
  b.pushRows = pushRows;
  b.touch = touchRead;
  b.brightness = brightness;
  b.bootPin = kBoot;
  b.brightActive = 255; b.brightIdle = 40;
  b.boardId = boardId;
  gridAppSetup(b, "0.1.0");
#ifdef P4_WIFI_SCAN
  // Bring-up only: report RF visibility without printing nearby network names
  // or any password. Leave the shared connection state machine in charge after.
  esp_log_level_set("*", ESP_LOG_INFO);
  if (WiFi.mode(WIFI_STA)) {
    const int count = WiFi.scanNetworks(false, true);
    int match = -1;
    for (int i = 0; i < count; ++i) {
      if (WiFi.SSID(i) == net_link::wifi.ssid) { match = i; break; }
    }
    Serial.printf("wifi scan: count %d, configured network %s, channel %d, RSSI %d\n",
                  count, match >= 0 ? "found" : "not found",
                  match >= 0 ? int(WiFi.channel(match)) : 0,
                  match >= 0 ? int(WiFi.RSSI(match)) : 0);
    WiFi.scanDelete();
    WiFi.mode(WIFI_OFF);
  } else {
    Serial.println("wifi scan: C6 station initialization failed");
  }
#endif
}

void loop() { gridAppLoop(); }
