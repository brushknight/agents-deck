#pragma once
// The AMOLED's QSPI on the RP2350: a PIO state machine that clocks four data
// lines, fed by DMA. Write only (the panel is never read).
//
// The SH8601 and CO5300 take a register write as one opcode (0x02), a 24-bit
// address (0x00, register, 0x00) and the parameters, all on D0; and pixels as
// opcode 0x32 and the address of RAMWR (0x00, 0x2C, 0x00) on D0, then the
// pixels on D0-D3. One program does both: every word it sends is 32 bits, 4
// at a time, and a byte meant for D0 alone is spread out to one bit per
// nibble (spread()), as Waveshare's own V2 driver does. So there is never a
// second program to switch to.
//
// Chip select is a plain GPIO, held low for one command or one frame.
#include <Arduino.h>
#include <hardware/dma.h>
#include <hardware/gpio.h>
#include <hardware/pio.h>
#include <hardware/pio_instructions.h>

#include <initializer_list>

namespace amoled_qspi {

static PIO pio = nullptr;
static uint sm = 0;
static int dma = -1;
static dma_channel_config dmaCfg;
static uint pinCs = 0;
static float clkDiv = 2.f;
static uint16_t code[2];

// A byte for D0 alone: bit 7 in the first nibble's low bit, bit 0 in the last's.
static inline uint32_t spread(uint8_t b) {
  uint32_t w = 0;
  for (int i = 7; i >= 0; i--) w = w << 4 | ((b >> i) & 1u);
  return w;
}

static inline void put(uint8_t b) { pio_sm_put_blocking(pio, sm, spread(b)); }

static inline void select() { gpio_put(pinCs, 0); }

// Chip select up once the last word has left: the FIFO is empty, then the
// word in the shift register takes 8 outs of 2 PIO cycles each.
static inline void deselect() {
  while (!pio_sm_is_tx_fifo_empty(pio, sm)) {
  }
  delayMicroseconds(1 + (unsigned)(clkDiv / 8.f));
  gpio_put(pinCs, 1);
}

// Pins: chip select, clock, and D0 (D1-D3 follow it). div: PIO clock divider
// (the clock is the system clock / div / 2).
static bool begin(uint cs, uint sck, uint d0, float div) {
  pinCs = cs;
  clkDiv = div;
  gpio_init(cs);
  gpio_set_dir(cs, GPIO_OUT);
  gpio_put(cs, 1);

  // out pins, 4  side 0   (clock low: the data changes)
  // nop          side 1   (clock high: the panel takes it)
  code[0] = (uint16_t)(pio_encode_out(pio_pins, 4) | pio_encode_sideset(1, 0));
  code[1] = (uint16_t)(pio_encode_nop() | pio_encode_sideset(1, 1));
  pio_program prog{};
  prog.instructions = code;
  prog.length = 2;
  prog.origin = -1;

  int s = -1;
  for (PIO p : {pio0, pio1}) {
    if (!pio_can_add_program(p, &prog)) continue;
    s = pio_claim_unused_sm(p, false);
    if (s >= 0) {
      pio = p;
      break;
    }
  }
  if (s < 0) return false;
  sm = (uint)s;
  const uint offset = pio_add_program(pio, &prog);

  pio_sm_config c = pio_get_default_sm_config();
  sm_config_set_wrap(&c, offset, offset + 1);
  sm_config_set_sideset(&c, 1, false, false);
  sm_config_set_sideset_pins(&c, sck);
  sm_config_set_out_pins(&c, d0, 4);
  sm_config_set_out_shift(&c, false, true, 32);   // most significant nibble first, a word at a time
  sm_config_set_fifo_join(&c, PIO_FIFO_JOIN_TX);
  sm_config_set_clkdiv(&c, div);
  pio_gpio_init(pio, sck);
  for (uint i = 0; i < 4; i++) pio_gpio_init(pio, d0 + i);
  pio_sm_set_pins_with_mask(pio, sm, 0, (1u << sck) | (0xFu << d0));
  pio_sm_set_consecutive_pindirs(pio, sm, sck, 1, true);
  pio_sm_set_consecutive_pindirs(pio, sm, d0, 4, true);
  pio_sm_init(pio, sm, offset, &c);
  pio_sm_set_enabled(pio, sm, true);

  // Pixels: 32-bit reads, bytes reversed so they go out in memory order
  // (the canvas keeps them big-endian, high byte first, as the panel wants).
  dma = dma_claim_unused_channel(false);
  if (dma < 0) return false;
  dmaCfg = dma_channel_get_default_config((uint)dma);
  channel_config_set_transfer_data_size(&dmaCfg, DMA_SIZE_32);
  channel_config_set_read_increment(&dmaCfg, true);
  channel_config_set_write_increment(&dmaCfg, false);
  channel_config_set_bswap(&dmaCfg, true);
  channel_config_set_dreq(&dmaCfg, pio_get_dreq(pio, sm, true));
  return true;
}

// A register and its parameters.
static void command(uint8_t reg, const uint8_t* data = nullptr, size_t n = 0) {
  select();
  put(0x02);
  put(0x00);
  put(reg);
  put(0x00);
  for (size_t i = 0; i < n; i++) put(data[i]);
  deselect();
}

static void command(uint8_t reg, std::initializer_list<uint8_t> data) { command(reg, data.begin(), data.size()); }

// The window the next pixels fill: columns x0..x1, rows y0..y1, inclusive.
static void window(uint16_t x0, uint16_t y0, uint16_t x1, uint16_t y1) {
  command(0x2A, {(uint8_t)(x0 >> 8), (uint8_t)x0, (uint8_t)(x1 >> 8), (uint8_t)x1});
  command(0x2B, {(uint8_t)(y0 >> 8), (uint8_t)y0, (uint8_t)(y1 >> 8), (uint8_t)y1});
  command(0x2C);
}

// RGB565 pixels into the window, big-endian in memory; count even (whole
// 32-bit words) and the buffer 4-byte aligned.
static void pixels(const uint16_t* px, size_t count) {
  select();
  put(0x32);
  put(0x00);
  put(0x2C);
  put(0x00);
  dma_channel_configure((uint)dma, &dmaCfg, &pio->txf[sm], px, count / 2, true);
  dma_channel_wait_for_finish_blocking((uint)dma);
  deselect();
}

// count pixels (even) of one colour into the window, two to a word.
static void fill(uint32_t twoPixels, size_t count) {
  static uint32_t word;
  word = twoPixels;
  dma_channel_config c = dmaCfg;
  channel_config_set_read_increment(&c, false);
  select();
  put(0x32);
  put(0x00);
  put(0x2C);
  put(0x00);
  dma_channel_configure((uint)dma, &c, &pio->txf[sm], &word, count / 2, true);
  dma_channel_wait_for_finish_blocking((uint)dma);
  deselect();
}

}  // namespace amoled_qspi
