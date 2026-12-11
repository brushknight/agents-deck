#pragma once
// A touch board's way to the deck: USB serial, Wi-Fi once it is paired, or
// Bluetooth LE (docs/link/protocol.md, "Pairing and Wi-Fi" and "Bluetooth").
// Shared by every board that runs panel-core; grid_app.h and round_app.h use
// it. Arduino on ESP32 only.
//
//   - Pairing: on USB (or an encrypted, bonded Bluetooth link), approved,
//     and the deck doesn't hold this board's certificate
//     (Welcome.cert_serial): a key on the chip, a CSR, the certificate back;
//     all of it kept in NVS ("decklink").
//   - Wi-Fi credentials come over USB or Bluetooth (WifiConfig) and go to
//     NVS; the board tries them once at once, staying where it is, and
//     reports how it went.
//   - Which link: net_model.h (USB at boot if a deck answers there, else
//     Wi-Fi; USB again as soon as its deck shows up) and ble_model.h (when
//     Bluetooth carries the session instead, by the deck's preference).
//     Never two sessions at once: a link that takes over closes the other.
//   - Over Wi-Fi: join, find the deck (mDNS for its .local name, then its
//     addresses), TLS 1.3 with the certificate (deck_tls.h, in a task of its
//     own so the screen keeps drawing), and a second Deck Link core on it.
//   - Over Bluetooth: ble_link.h (the GATT service, pairing with a passkey on
//     the screen, the bond) and a third Deck Link core on its byte stream
//     (deck_ble.h). LinkConfig sets the preference (auto, wifi, ble), kept in
//     NVS. Holding BOOT forgets the bond (ble_model.h).
//
//   - Firmware updates over Wi-Fi: ota.h (the offer, the download, the
//     confirm after the restart); the screen follows view().ota. Bluetooth
//     stops while one downloads (the heap goes to TLS) and starts again after.
//
// Builds without TLS 1.3 (arduino-esp32 2.0.x) get the USB-only part:
// active() is always the USB link, the deck hears "no Wi-Fi" and "no
// Bluetooth" (501), and the kit refuses firmware offers.
#if defined(ARDUINO)
#include <Arduino.h>

#include "deck_link.h"
#include "deck_net_config.h"
#include "deck_pair.h"
#include "deck_store.h"
#include "deck_tls.h"
#include "net_model.h"

#if DECK_LINK_HAS_TLS13
#include <ESPmDNS.h>
#include <WiFi.h>
#endif

#ifndef NET_LOG
#define NET_LOG(...) do {} while (0)
#endif

#include "ble_link.h"
#include "ota.h"

namespace net_link {

struct Hooks {
  void (*switched)(NetVia via);       // the link the screen follows changed: start the fleet over
  void (*toast)(const char* text);    // a short note on the screen
};

static NetPlan plan;
static Hooks hooks;
static deck_link_t* usb = nullptr;    // the USB core (DeckLink::core())
static deck_kv_t kv;
static bool kvOk = false;
static deck_cert_t cert;              // about 2 KB: static, not on a stack
static deck_wifi_t wifi;
static deck_pairing_t pairing;
static uint32_t lastPairAt = 0;
static char boardName[40] = "";
static bool statusDue = false;        // send NetStatus from loop(): after the Result the deck waits for
static NetUplink uplink = NetUplink::Auto;   // the deck's preference (LinkConfig)

// The switches on the board's own panel (control_panel.h): a radio turned off
// there stays off, across restarts, until it is turned on there again. Kept
// in NVS next to the rest (one byte: bit 0 Wi-Fi off, bit 1 Bluetooth off).
static bool wifiSwitchedOff = false, bleSwitchedOff = false;
static uint32_t bleLastTry = 0;        // when the Bluetooth stack was last started (0: start it now)
constexpr const char* kRadioKey = "pc_radio";

static void radioLoad() {
  uint8_t v = 0;
  size_t len = sizeof v;
  if (kvOk && kv.get && kv.get(kv.user, kRadioKey, &v, &len) && len == 1) {
    wifiSwitchedOff = v & 1;
    bleSwitchedOff = v & 2;
  }
}

static void radioSave() {
  const uint8_t v = (uint8_t)((wifiSwitchedOff ? 1 : 0) | (bleSwitchedOff ? 2 : 0));
  if (kvOk && kv.set) (void)kv.set(kv.user, kRadioKey, &v, 1);
}

static bool hasCert() { return deck_cert_valid(&cert); }
// Wi-Fi could work (a network, a certificate, TLS 1.3), the preference lets the board use it, and it isn't switched off.
static bool canWifi() {
  return DECK_LINK_HAS_TLS13 && kvOk && wifi.ssid[0] && hasCert() && uplinkAllowsWifi(uplink) && !wifiSwitchedOff;
}

#if DECK_LINK_HAS_TLS13
static deck_link_t wcore;             // the Wi-Fi core
static deck_tls_t tls;
static bool tlsUp = false;
static uint32_t tlsSince = 0;

// The connect task's result (main loop reads it once the task is done).
enum class Conn : uint8_t { Idle, Running, Done };
static volatile Conn conn = Conn::Idle;
static volatile deck_tls_err_t connErr = DECK_TLS_OK;
static volatile bool connAbandon = false;   // USB took over while it ran
static char connHost[DECK_HOST_SIZE] = "";
static char connAddr[48] = "";              // where connHost resolved to

// Wi-Fi events (from the Wi-Fi task).
static volatile bool evJoined = false, evLost = false;
static volatile uint8_t evReason = 0;
static bool wifiOn = false;
static bool mdnsOn = false;

// A test of new credentials while on USB (or Bluetooth).
static bool testing = false;
static uint32_t testUntil = 0;
static char testedIp[16] = "";
static int8_t testedRssi = 0;
static agentsdeck_link_v1_WifiState testResult = agentsdeck_link_v1_WifiState_WIFI_UNSPECIFIED;
#endif

#if PANEL_HAS_BLE
static deck_link_t bcore;             // the Bluetooth core
static bool bleCarrying = false;      // bcore has the session
static bool bleWanted = false;        // ble_model.h's choice, this loop
static bool bleOn = false;            // the stack runs (not during a firmware update)
// PANEL_BLE_PAUSE_TO_JOIN (a board short of internal RAM: the 4″): the stack
// steps aside while the board joins a network and while it stays joined, and
// comes back once Wi-Fi is no longer connected. With it up such a board never
// finishes the 802.11 authentication (issue #141: AUTH_EXPIRE every time, 7 KB
// of heap left); and with Wi-Fi joined, the stack can't start again (NimBLE
// runs out of memory, rc 6, and the board restarts).
#ifdef PANEL_BLE_PAUSE_TO_JOIN
static bool blePausedToJoin = false;
#endif
static BleForget forget;
static bool pressBoot = false, pressTouch = false;
static BlePhase lastBlePhase = BlePhase::Off;
static const char* infoId = "";
static const char* infoFw = "";
#endif

// ---------------------------------------------------------------- NetStatus

static deck_link_t* active() {
#if PANEL_HAS_BLE
  if (bleCarrying) return &bcore;
#endif
#if DECK_LINK_HAS_TLS13
  if (plan.view.via == NetVia::Wifi && tlsUp) return &wcore;
#endif
  return usb;
}

#if PANEL_HAS_BLE
// Bluetooth is what the screen shows: it carries the session, or it is
// where the board waits for its deck (no USB deck, Wi-Fi not trying).
static bool bleShown() {
  if (bleCarrying) return true;
  if (!bleOn || deck_link_state(usb) == DECK_LINK_ONLINE) return false;
  return bleWanted && plan.view.via != NetVia::Wifi;
}
#endif

static NetView view() {
  NetView v = plan.view;
  v.ota = ota::view;
  v.uplink = uplink;
#if PANEL_HAS_BLE
  if (bleOn) v.ble = ble_link::view();
  v.ble.capable = true;
  snprintf(v.ble.name, sizeof v.ble.name, "%s", ble_link::bleName());
  v.ble.carrying = bleCarrying;
  v.ble.forgetAsk = forget.asking;
  if (bleShown()) v.via = NetVia::Ble;
#endif
  return v;
}

// Over Wi-Fi or Bluetooth but not (yet) talking to the deck: the screen shows where it is.
static bool wifiPending() {
#if PANEL_HAS_BLE
  if (bleShown()) return !bleCarrying;
#endif
#if DECK_LINK_HAS_TLS13
  return plan.view.via == NetVia::Wifi && !tlsUp;
#else
  return false;
#endif
}

static void sendStatus() {
  deck_link_t* c = active();
  if (!c || !deck_link_online(c)) return;
  agentsdeck_link_v1_NetStatus s = agentsdeck_link_v1_NetStatus_init_zero;
  s.transport = c == usb ? agentsdeck_link_v1_Transport_TRANSPORT_SERIAL : agentsdeck_link_v1_Transport_TRANSPORT_WIFI;
  s.has_cert = hasCert();
  s.uplink = (agentsdeck_link_v1_Uplink)uplink;
#if PANEL_HAS_BLE
  if (c == &bcore) s.transport = agentsdeck_link_v1_Transport_TRANSPORT_BLE;
  if (bleOn && ble_link::centralSecure()) s.ble = agentsdeck_link_v1_BleState_BLE_CONNECTED;
  else s.ble = ble_link::isBonded() ? agentsdeck_link_v1_BleState_BLE_BONDED : agentsdeck_link_v1_BleState_BLE_SETUP;
#else
  s.ble = agentsdeck_link_v1_BleState_BLE_UNSUPPORTED;
#endif
  snprintf(s.ssid, sizeof s.ssid, "%s", wifi.ssid);
#if DECK_LINK_HAS_TLS13
  if (!wifi.ssid[0]) {
    s.wifi = agentsdeck_link_v1_WifiState_WIFI_NOT_SET;
  } else if (testing) {
    s.wifi = agentsdeck_link_v1_WifiState_WIFI_JOINING;
  } else if (plan.view.via == NetVia::Usb) {
    s.wifi = testResult != agentsdeck_link_v1_WifiState_WIFI_UNSPECIFIED ? testResult
                                                                         : agentsdeck_link_v1_WifiState_WIFI_IDLE;
    if (s.wifi == agentsdeck_link_v1_WifiState_WIFI_IDLE) {
      snprintf(s.ip, sizeof s.ip, "%s", testedIp);
      s.rssi = testedRssi;
    }
  } else {
    switch (plan.view.phase) {
      case NetPhase::Joining:         s.wifi = agentsdeck_link_v1_WifiState_WIFI_JOINING; break;
      case NetPhase::WrongPassword:   s.wifi = agentsdeck_link_v1_WifiState_WIFI_WRONG_PASSWORD; break;
      case NetPhase::NoNetwork:       s.wifi = agentsdeck_link_v1_WifiState_WIFI_NO_NETWORK; break;
      case NetPhase::WifiFailed:
      case NetPhase::NoAnswer:        s.wifi = agentsdeck_link_v1_WifiState_WIFI_FAILED; break;
      case NetPhase::DeckUnreachable: s.wifi = agentsdeck_link_v1_WifiState_WIFI_DECK_UNREACHABLE; break;
      case NetPhase::CertRejected:    s.wifi = agentsdeck_link_v1_WifiState_WIFI_CERT_REJECTED; break;
      default:                        s.wifi = agentsdeck_link_v1_WifiState_WIFI_CONNECTED; break;
    }
    if (WiFi.isConnected()) {
      snprintf(s.ip, sizeof s.ip, "%s", WiFi.localIP().toString().c_str());
      s.rssi = WiFi.RSSI();
    }
  }
#else
  s.wifi = agentsdeck_link_v1_WifiState_WIFI_UNSUPPORTED;
#endif
  deck_net_status(c, &s);
}

// ---------------------------------------------------------------- Wi-Fi

#if DECK_LINK_HAS_TLS13
static NetPhase phaseOf(uint8_t reason) {
  switch (reason) {
    case WIFI_REASON_4WAY_HANDSHAKE_TIMEOUT:
    case WIFI_REASON_HANDSHAKE_TIMEOUT:
    case WIFI_REASON_AUTH_FAIL:
      return NetPhase::WrongPassword;
    // No answer to the 802.11 authentication, which comes before the password
    // is used (the access point logs nothing). Seen with the radio busy with
    // Bluetooth on a board short of internal RAM (issue #141).
    case WIFI_REASON_AUTH_EXPIRE:
      return NetPhase::NoAnswer;
    case WIFI_REASON_NO_AP_FOUND:
    case WIFI_REASON_NO_AP_FOUND_W_COMPATIBLE_SECURITY:
    case WIFI_REASON_NO_AP_FOUND_IN_AUTHMODE_THRESHOLD:
    case WIFI_REASON_NO_AP_FOUND_IN_RSSI_THRESHOLD:
      return NetPhase::NoNetwork;
    default:
      return NetPhase::WifiFailed;
  }
}

static agentsdeck_link_v1_WifiState stateOf(NetPhase p) {
  switch (p) {
    case NetPhase::WrongPassword: return agentsdeck_link_v1_WifiState_WIFI_WRONG_PASSWORD;
    case NetPhase::NoNetwork:     return agentsdeck_link_v1_WifiState_WIFI_NO_NETWORK;
    default:                      return agentsdeck_link_v1_WifiState_WIFI_FAILED;
  }
}

static void onWifiEvent(arduino_event_id_t event, arduino_event_info_t info) {
  if (event == ARDUINO_EVENT_WIFI_STA_GOT_IP) {
    evJoined = true;
  } else if (event == ARDUINO_EVENT_WIFI_STA_DISCONNECTED) {
    // Our own disconnect (WiFi.begin starts with one) isn't a failure.
    if (info.wifi_sta_disconnected.reason == WIFI_REASON_ASSOC_LEAVE) return;
    evReason = info.wifi_sta_disconnected.reason;
    evLost = true;
  }
}

// Before a join: the Bluetooth stack goes (PANEL_BLE_PAUSE_TO_JOIN), unless a
// central is connected: Bluetooth may carry the session, or this very test.
// bleLoop() starts it again once Wi-Fi is no longer joining or connected.
static void blePauseToJoin() {
#if PANEL_HAS_BLE && defined(PANEL_BLE_PAUSE_TO_JOIN)
  if (!bleOn || ble_link::connected()) return;
  NET_LOG("net: Bluetooth steps aside while Wi-Fi joins");
  ble_link::stop();   // nothing to hand over: no central, so Bluetooth carries nothing
  bleOn = false;
  bleWanted = false;
  blePausedToJoin = true;
#endif
}

static void wifiStart() {
  evJoined = evLost = false;
  blePauseToJoin();
  if (!wifiOn) {
    WiFi.persistent(false);         // the credentials live in our NVS namespace, not the driver's
    WiFi.mode(WIFI_STA);
    WiFi.setAutoReconnect(false);   // net_model.h decides when to try again
    WiFi.setSleep(true);            // modem sleep: also what Wi-Fi and Bluetooth sharing the radio need
    wifiOn = true;
  } else {
    WiFi.disconnect(false, false);
  }
  NET_LOG("net: joining %s", wifi.ssid);
  WiFi.begin(wifi.ssid, wifi.password[0] ? wifi.password : nullptr);
}

static void wifiStop() {
  if (!wifiOn) return;
  if (mdnsOn) {
    MDNS.end();
    mdnsOn = false;
  }
  WiFi.disconnect(true, false);
  WiFi.mode(WIFI_OFF);
  wifiOn = false;
  evJoined = evLost = false;
  NET_LOG("net: Wi-Fi off");
}

// ---------------------------------------------------------------- TLS

// Where a host is: an address as is; a .local name through mDNS. "" when not found.
static void resolve(const char* host, char* out, size_t cap) {
  out[0] = '\0';
  const size_t n = strlen(host);
  if (n > 6 && strcasecmp(host + n - 6, ".local") == 0) {
    char label[DECK_HOST_SIZE];
    snprintf(label, sizeof label, "%.*s", (int)(n - 6), host);
    if (!mdnsOn) mdnsOn = MDNS.begin(boardName[0] ? boardName : "agents-deck-board");
    IPAddress ip = MDNS.queryHost(label, 2500);
    if (ip != IPAddress((uint32_t)0)) snprintf(out, cap, "%s", ip.toString().c_str());
    return;
  }
  snprintf(out, cap, "%s", host);
}

static void connectTask(void*) {
  deck_tls_err_t e = DECK_TLS_CONNECT;
  for (uint8_t i = 0; i < cert.host_count && !connAbandon; i++) {
    char addr[48];
    resolve(cert.hosts[i], addr, sizeof addr);
    if (!addr[0]) {
      NET_LOG("net: %s didn't resolve", cert.hosts[i]);
      e = DECK_TLS_RESOLVE;
      continue;
    }
    e = deck_tls_open(&tls, &cert, cert.hosts[i], addr, 6000);
    if (e == DECK_TLS_OK) snprintf(connAddr, sizeof connAddr, "%s", addr);
    NET_LOG("net: %s (%s): %s, mbedtls -0x%04x, alert %d", cert.hosts[i], addr, deck_tls_strerror(e),
            (unsigned)-tls.mbedtls_error, tls.alert);
    if (e == DECK_TLS_OK) {
      snprintf(connHost, sizeof connHost, "%s", cert.hosts[i]);
      break;
    }
    deck_tls_close(&tls);
    if (e == DECK_TLS_CERT_REJECTED) break;
  }
  connErr = e;
  conn = Conn::Done;
  vTaskDelete(nullptr);
}

static void connectStart() {
  if (conn == Conn::Running) return;
  connAbandon = false;
  conn = Conn::Running;
  // mbedTLS's handshake wants a deep stack; core 0, beside the Wi-Fi driver.
  if (xTaskCreatePinnedToCore(connectTask, "deck-tls", 12288, nullptr, 1, nullptr, 0) != pdPASS) {
    connErr = DECK_TLS_CONNECT;
    conn = Conn::Done;
  }
}

static void tlsDown() {
  if (!tlsUp) return;
  deck_tls_close(&tls);
  tlsUp = false;
}
#endif

// ---------------------------------------------------------------- Bluetooth

#if PANEL_HAS_BLE
// The session leaves Bluetooth (another link has it, or the link went).
// dropCentral: let the central go too (the board then advertises on standby,
// so its deck can come back when Bluetooth is wanted again).
static void bleStop(bool dropCentral) {
  if (!bleCarrying) return;
  bleCarrying = false;
  deck_ble_close(ble_link::bytes());
  if (dropCentral) ble_link::disconnect();
  NET_LOG("net: Bluetooth gives the session up");
}

// The stack, the forget gesture, which link carries the session, and the
// Bluetooth core's bytes. Every loop.
static void bleLoop(uint32_t now) {
  // A firmware update downloading: the stack goes (its TLS wants the heap); back after.
  const bool updating = ota::view.phase == OtaPhase::Downloading || ota::view.phase == OtaPhase::Verifying ||
                        ota::view.phase == OtaPhase::Restarting;
  // Switched off on the board's panel: the stack goes too, and stays away.
  bool away = updating || bleSwitchedOff;
#if defined(PANEL_BLE_PAUSE_TO_JOIN) && DECK_LINK_HAS_TLS13
  // Away while the board joins a network and while it is joined, however that
  // came about (blePauseToJoin before a join; the driver also joins on its own
  // after a failed try): the network holds the internal RAM the stack needs,
  // and with both up the board had 5 KB left and never reached the deck. Not
  // while a central is connected (Bluetooth may carry the session). Back once
  // Wi-Fi is no longer connected: the join failed, or the link went.
  const bool wifiBusy =
      testing || (plan.view.via == NetVia::Wifi && plan.view.phase == NetPhase::Joining) || WiFi.isConnected();
  if (wifiBusy && !(bleOn && ble_link::connected())) {
    if (!blePausedToJoin && bleOn) NET_LOG("net: Wi-Fi is up, Bluetooth steps aside");
    blePausedToJoin = true;
    away = true;
  } else if (blePausedToJoin) {
    blePausedToJoin = false;
    bleLastTry = 0;   // start it now, not after the usual 30 s
    NET_LOG("net: Wi-Fi not connected, Bluetooth comes back");
  }
#endif
  if (away && bleOn) {
    bleStop(true);
    ble_link::stop();
    bleOn = false;
  } else if (!away && !bleOn) {
    if (!bleLastTry || now - bleLastTry > 30000) {   // not every loop if it can't start
      bleLastTry = now ? now : 1;
      bleOn = ble_link::begin(AGENTS_DECK_BOARD, infoId, infoFw);
    }
  }
  // Holding BOOT (or the screen on a notice) asks; pressing again forgets.
  const ForgetEvent fe = bleForgetInput(forget, pressBoot || pressTouch, bleOn && ble_link::isBonded(), now);
  if (fe == ForgetEvent::Forget) {
    bleStop(false);
    const bool ok = ble_link::forget();
    NET_LOG("net: Bluetooth bond forgotten (%s)", ok ? "ok" : "FAILED");
    if (hooks.toast) hooks.toast(ok ? "Bluetooth forgotten" : "couldn't forget");
    statusDue = true;
  }
  if (!bleOn) {
    bleWanted = false;
    return;
  }
  ble_link::poll();
  const bool usbHolds = deck_link_state(usb) == DECK_LINK_ONLINE || netUsbHolds(plan, now);
  const bool wifiUp = tlsUp && plan.view.via == NetVia::Wifi;
  const bool secure = ble_link::centralSecure();
  const bool intro = bleIntroducing(secure, ble_link::secureForMs(), ble_link::carriedNow());
  const BleDecision d = bleDecide(uplink, usbHolds, wifiUp, canWifi(), ble_link::isBonded(), secure, intro);
  bleWanted = d.wanted;
  ble_link::advertise(d.advertise);
  if (d.dropCentral) ble_link::disconnect();
  const bool ready = ble_link::ready();
  if (bleCarrying && (!ready || !d.wanted)) {
    bleStop(ready);
    if (hooks.switched) hooks.switched(plan.view.via);
  }
  if (!bleCarrying && ready && d.wanted) {
    NET_LOG("net: Bluetooth takes the session (MTU %u)", (unsigned)ble_link::attMtu());
    deck_ble_open(ble_link::bytes(), ble_link::attMtu());
    bleCarrying = true;
    ble_link::markCarried();
    if (hooks.switched) hooks.switched(NetVia::Ble);
    deck_link_begin(&bcore);   // Hello over Bluetooth
  }
  if (bleCarrying) {
    deck_ble_rx_feed(ble_link::bytes(), &bcore, 8192);
    deck_link_poll(&bcore);
    deck_ble_pump(ble_link::bytes(), 16);
  }
  const BlePhase ph = ble_link::view().phase;
  if (ph != lastBlePhase) {
    // A passkey just accepted: say so (the computer may still be adding it).
    if (lastBlePhase == BlePhase::Pairing && ph == BlePhase::Connected && hooks.toast) hooks.toast("Bluetooth paired");
    lastBlePhase = ph;
    statusDue = true;          // the deck hears the bond and the connection change
  }
}
#endif

// ---------------------------------------------------------------- the plan

static void apply(NetAction a) {
#if DECK_LINK_HAS_TLS13
  switch (a) {
    case NetAction::StartWifi:
      testing = false;
      wifiStart();
      break;
    case NetAction::ConnectDeck:
      connectStart();
      break;
    case NetAction::BackToUsb:
      NET_LOG("net: back to USB");
      if (conn == Conn::Running) connAbandon = true;
      tlsDown();
      wifiStop();
      if (hooks.switched) hooks.switched(NetVia::Usb);
      break;
    default:
      break;
  }
#else
  (void)a;
#endif
}

// ---------------------------------------------------------------- the links' callbacks

// A Welcome on any link: the deck is there, so a new firmware keeps itself.
static void confirmFirmware() {
  if (ota::welcome() && hooks.toast) hooks.toast("update installed");
}

// Pairing for Wi-Fi, on a link that may carry it (USB, or an encrypted and
// bonded Bluetooth link): approved, and the deck doesn't hold our certificate.
static void maybePair(deck_link_t* c, bool approved) {
  // A request nobody answered (an older deck ignores it, or the deck went away): forget it.
  if (pairing.seq && millis() - lastPairAt > 10000) deck_pair_cancel(&pairing);
  if (approved && DECK_LINK_HAS_TLS13 && kvOk && !pairing.seq && deck_cert_needed(&cert, deck_link_cert_serial(c)) &&
      (!lastPairAt || millis() - lastPairAt > 10000)) {
    lastPairAt = millis();
    const uint32_t seq = deck_pair_request(c, &pairing, boardName);
    NET_LOG("net: pairing, seq %u", (unsigned)seq);
    (void)seq;
  }
}

// Every Welcome on the USB link: USB wins, and pairing when needed.
static void usbWelcome(bool approved, const char* name) {
  confirmFirmware();
  if (name && name[0]) snprintf(boardName, sizeof boardName, "%s", name);
#if PANEL_HAS_BLE
  if (bleCarrying) {               // the cable's deck takes over from Bluetooth
    bleStop(true);
    if (hooks.switched) hooks.switched(NetVia::Usb);
  }
#endif
  apply(netStep(plan, millis(), true, canWifi()));
  maybePair(usb, approved);
  sendStatus();
}

static void certIssued(uint32_t seq, const agentsdeck_link_v1_CertIssued* in) {
  deck_cert_t next;
  if (!deck_pair_accept(&pairing, seq, in, &next)) return;
  if (!deck_store_save_cert(&kv, &next)) {
    NET_LOG("net: can't save the certificate");
    return;
  }
  cert = next;
  memset(&next, 0, sizeof next);
  plan.view.phase = plan.view.phase == NetPhase::CertRejected ? NetPhase::Off : plan.view.phase;
  NET_LOG("net: paired as %s, certificate %s", cert.device_name, cert.cert_serial);
  if (hooks.toast) hooks.toast("paired for Wi-Fi");
  sendStatus();
}

static void result(uint32_t seq, uint32_t code) {
  if (pairing.seq && seq == pairing.seq) {
    NET_LOG("net: pairing refused (%u)", (unsigned)code);
    deck_pair_cancel(&pairing);
  }
}

#if DECK_LINK_HAS_TLS13
static uint32_t wifiConfig(deck_link_t* c, const char* ssid, const char* password, bool forget) {
  // Credentials come over the cable, or an encrypted, bonded Bluetooth link; never over Wi-Fi.
#if PANEL_HAS_BLE
  if (c != usb && !(c == &bcore && bleCarrying)) return 403;
#else
  if (c != usb) return 403;
#endif
  if (!kvOk) return 500;
  if (plan.view.via == NetVia::Wifi) {   // (over Bluetooth) Wi-Fi was trying the old network: stop it first
    if (conn == Conn::Running) connAbandon = true;
    tlsDown();
    wifiStop();
    plan.view.via = NetVia::Usb;
    plan.view.phase = NetPhase::Off;
  }
  if (forget) {
    if (!deck_store_clear_wifi(&kv)) return 500;
    memset(&wifi, 0, sizeof wifi);
    netSetSsid(plan, "");
    testResult = agentsdeck_link_v1_WifiState_WIFI_UNSPECIFIED;
    testedIp[0] = '\0';
    if (hooks.toast) hooks.toast("Wi-Fi forgotten");
    statusDue = true;
    return 204;
  }
  const size_t sl = strlen(ssid), pl = strlen(password);
  if (sl == 0 || sl > 32 || (pl > 0 && pl < 8) || pl > 64) return 400;
  deck_wifi_t w;
  memset(&w, 0, sizeof w);
  memcpy(w.ssid, ssid, sl);
  memcpy(w.password, password, pl);
  const bool ok = deck_store_save_wifi(&kv, &w);
  if (ok) wifi = w;
  memset(&w, 0, sizeof w);
  if (!ok) return 500;
  netSetSsid(plan, wifi.ssid);
  // Try it now, staying on USB (or Bluetooth), and tell the deck how it went.
  testResult = agentsdeck_link_v1_WifiState_WIFI_UNSPECIFIED;
  testedIp[0] = '\0';
  testing = true;
  testUntil = millis() + 20000;
  wifiStart();
  if (hooks.toast) hooks.toast("trying Wi-Fi\xE2\x80\xA6");
  statusDue = true;
  return 204;
}

static void testDone(agentsdeck_link_v1_WifiState r) {
  testing = false;
  testResult = r == agentsdeck_link_v1_WifiState_WIFI_CONNECTED ? agentsdeck_link_v1_WifiState_WIFI_UNSPECIFIED : r;
  if (r == agentsdeck_link_v1_WifiState_WIFI_CONNECTED) {
    snprintf(testedIp, sizeof testedIp, "%s", WiFi.localIP().toString().c_str());
    testedRssi = (int8_t)WiFi.RSSI();
  }
  wifiStop();
  if (hooks.toast)
    hooks.toast(r == agentsdeck_link_v1_WifiState_WIFI_CONNECTED       ? "Wi-Fi works"
                : r == agentsdeck_link_v1_WifiState_WIFI_WRONG_PASSWORD ? "wrong password"
                : r == agentsdeck_link_v1_WifiState_WIFI_NO_NETWORK     ? "network not found"
                                                                        : "Wi-Fi failed");
  NET_LOG("net: test %s", testedIp[0] ? testedIp : "failed");
  sendStatus();
}
#endif

#if PANEL_HAS_BLE
// The deck's uplink preference (any link): kept in NVS, used at once.
static uint32_t linkConfig(deck_link_t*, agentsdeck_link_v1_Uplink u) {
  if ((unsigned)u > agentsdeck_link_v1_Uplink_UPLINK_BLE) return 400;
  if (!kvOk || !deck_store_save_uplink(&kv, u)) return 500;
  uplink = uplinkOf((uint32_t)u);
  NET_LOG("net: uplink preference %u", (unsigned)u);
  statusDue = true;
  return 204;
}
#endif

// The callback for the cores' on_link_config (nullptr: no Bluetooth here, the core answers 501).
static uint32_t (*linkConfigHook())(deck_link_t*, agentsdeck_link_v1_Uplink) {
#if PANEL_HAS_BLE
  return linkConfig;
#else
  return nullptr;
#endif
}

// ---------------------------------------------------------------- the panel's switches

// Wi-Fi and Bluetooth as the board's panel shows them: whether this firmware
// has them and whether they are switched on.
static bool wifiSwitch() { return !wifiSwitchedOff; }
static bool bleSwitch() { return !bleSwitchedOff; }
// A deck is bonded over Bluetooth (the panel says "paired").
static bool bleBonded() {
#if PANEL_HAS_BLE
  return bleOn && ble_link::isBonded();
#else
  return false;
#endif
}

// A switch flipped on the panel. Off: the radio stops at once (a session it
// carried goes back to USB, or to the other radio). On: it comes back by the
// usual rules.
static void setWifiSwitch(bool on) {
  if (wifiSwitchedOff == !on) return;
  wifiSwitchedOff = !on;
  radioSave();
  NET_LOG("net: Wi-Fi switched %s on the board", on ? "on" : "off");
  if (on) plan.nextTryAt = millis();   // no waiting out an old retry delay
  statusDue = true;
}

static void setBleSwitch(bool on) {
  if (bleSwitchedOff == !on) return;
  bleSwitchedOff = !on;
  radioSave();
  NET_LOG("net: Bluetooth switched %s on the board", on ? "on" : "off");
  if (on) bleLastTry = 0;
  statusDue = true;
}

// ---------------------------------------------------------------- the forget gesture

// BOOT is held (or not). Call it with the debounced level every loop.
static void bootPressed(bool down) {
#if PANEL_HAS_BLE
  pressBoot = down;
#else
  (void)down;
#endif
}

// A finger is on a notice screen (not on the agents). Call it every loop.
static void touchPressed(bool down) {
#if PANEL_HAS_BLE
  pressTouch = down;
#else
  (void)down;
#endif
}

// ---------------------------------------------------------------- setup and loop

// The USB link is up (deck.begin done). cfg is its configuration: the Wi-Fi
// and Bluetooth links get the same board, subscription and callbacks.
static void begin(deck_link_t* usbCore, const deck_link_config_t& cfg, const Hooks& h) {
  usb = usbCore;
  hooks = h;
  kvOk = deck_kv_nvs_open(&kv, "decklink");
  if (kvOk) {
    (void)deck_store_load_cert(&kv, &cert);
    (void)deck_store_load_wifi(&kv, &wifi);
#if PANEL_HAS_BLE
    uplink = uplinkOf((uint32_t)deck_store_load_uplink(&kv));
#endif
    radioLoad();
  }
  netBegin(plan, millis(), DECK_LINK_HAS_TLS13, wifi.ssid);
  NET_LOG("net: nvs %s, certificate %s, Wi-Fi %s, TLS 1.3 %s, Bluetooth %s, uplink %u", kvOk ? "ok" : "FAILED",
          hasCert() ? cert.cert_serial : "none", wifi.ssid[0] ? "set" : "not set", DECK_LINK_HAS_TLS13 ? "yes" : "no",
          PANEL_HAS_BLE ? "yes" : "no", (unsigned)uplink);
#if DECK_LINK_HAS_TLS13
  deck_link_config_t w = cfg;
  w.write = deck_tls_write;
  w.millis = [](void*) -> uint32_t { return (uint32_t)millis(); };
  w.user = &tls;
  w.on_wifi_config = nullptr;   // never over Wi-Fi
  deck_link_init(&wcore, &w);
  WiFi.onEvent(onWifiEvent);
#else
  (void)cfg;
#endif
#if PANEL_HAS_BLE
  infoId = cfg.board_id ? cfg.board_id : "";
  infoFw = cfg.firmware ? cfg.firmware : "";
  deck_ble_name(infoId, ble_link::name);
  deck_link_config_t b = cfg;
  b.write = deck_ble_write;
  b.millis = [](void*) -> uint32_t { return (uint32_t)millis(); };
  b.user = ble_link::bytes();
  deck_link_init(&bcore, &b);   // credentials and pairing allowed: the link is encrypted and bonded
#endif
}

// The callback for the USB core's on_wifi_config (nullptr: no Wi-Fi here, the core answers 501).
static uint32_t (*wifiConfigHook())(deck_link_t*, const char*, const char*, bool) {
#if DECK_LINK_HAS_TLS13
  return wifiConfig;
#else
  return nullptr;
#endif
}

// Runs the plan, the Wi-Fi events, the TLS link and Bluetooth. Call it every loop.
static void loop() {
  const uint32_t now = millis();
  if (statusDue) {
    statusDue = false;
    sendStatus();
  }
  ota::loop(active());
#if PANEL_HAS_BLE
  bleLoop(now);
#endif
#if DECK_LINK_HAS_TLS13
  // A credentials test on USB (or Bluetooth).
  if (testing) {
    if (evJoined) testDone(agentsdeck_link_v1_WifiState_WIFI_CONNECTED);
    else if (evLost) testDone(stateOf(phaseOf(evReason)));
    else if ((int32_t)(now - testUntil) >= 0) testDone(agentsdeck_link_v1_WifiState_WIFI_NO_NETWORK);
    return;
  }
  const NetView before = plan.view;
  if (plan.view.via == NetVia::Wifi && evLost) {
    evLost = false;
    NET_LOG("net: Wi-Fi lost, reason %u", (unsigned)evReason);
    if (conn == Conn::Running) connAbandon = true;
    tlsDown();
    netWifiFailed(plan, now, phaseOf(evReason));
  }
  if (plan.view.via == NetVia::Wifi && evJoined) {
    evJoined = false;
    NET_LOG("net: joined, %s", WiFi.localIP().toString().c_str());
    apply(netJoined(plan));
  }
  if (conn == Conn::Done) {
    conn = Conn::Idle;
    if (connAbandon || plan.view.via != NetVia::Wifi) {
      deck_tls_close(&tls);
    } else if (connErr == DECK_TLS_OK) {
#if PANEL_HAS_BLE
      bleStop(true);               // Wi-Fi takes the session: one at a time
#endif
      tlsUp = true;
      tlsSince = now;
      netDeckUp(plan);
      if (hooks.switched) hooks.switched(NetVia::Wifi);
      deck_link_begin(&wcore);   // Hello over TLS
    } else {
      netDeckFailed(plan, now, connErr == DECK_TLS_CERT_REJECTED);
    }
  }
  if (tlsUp) {
    uint8_t buf[512];
    for (int i = 0; i < 16; i++) {
      const int n = deck_tls_read(&tls, buf, sizeof buf);
      if (n > 0) {
        deck_link_feed(&wcore, buf, (size_t)n);
        continue;
      }
      if (n < 0) {
        NET_LOG("net: TLS closed: %s", deck_tls_strerror((deck_tls_err_t)-n));
        const bool refused = now - tlsSince < 15000;   // the deck ended it at once: it has this board on USB or Bluetooth
        tlsDown();
        netDeckFailed(plan, now, -n == DECK_TLS_CERT_REJECTED);
        // Wait a minute before Wi-Fi again: each try holds the loop for
        // seconds, and the USB deck's answer must get through meanwhile.
        if (refused) plan.nextTryAt = now + plan.retryDeckMaxMs;
      }
      break;
    }
    if (tlsUp) {
      deck_link_poll(&wcore);
      // Silent for 20 s on Wi-Fi: the connection is gone; start over.
      if (deck_link_state(&wcore) == DECK_LINK_OFFLINE && now - tlsSince > 20000) {
        tlsDown();
        netDeckFailed(plan, now, false);
      }
    }
  }
  apply(netStep(plan, now, deck_link_state(usb) == DECK_LINK_ONLINE, canWifi()));
  if (before.via != plan.view.via || before.phase != plan.view.phase) sendStatus();
#else
  (void)now;
#endif
}

// A Welcome on the Wi-Fi or Bluetooth link: the deck hears how the board is
// connected; over Bluetooth the board pairs for Wi-Fi when it needs to.
static void netWelcome(deck_link_t* ctx, bool approved, const char* name) {
  confirmFirmware();
#if PANEL_HAS_BLE
  if (ctx == &bcore) {
    if (name && name[0]) snprintf(boardName, sizeof boardName, "%s", name);
    maybePair(ctx, approved);
  }
#else
  (void)ctx, (void)approved, (void)name;
#endif
  sendStatus();
}

#if DECK_LINK_HAS_TLS13
// The deck offers a new firmware (any link; ota.h refuses it on USB).
static void firmwareOffer(deck_link_t* ctx, const agentsdeck_link_v1_FirmwareOffer* o) {
#if PANEL_HAS_BLE
  if (ctx == &bcore) {   // the image comes over Wi-Fi only (TLS, its certificate)
    deck_firmware_status(ctx, agentsdeck_link_v1_FirmwareState_FIRMWARE_REFUSED, 0,
                         "on Bluetooth: update it over Wi-Fi or USB");
    return;
  }
#endif
  const bool onWifi = ctx == &wcore && tlsUp;
  ota::offered(ctx, o, onWifi, &cert, connHost, connAddr);
}
#endif

// The callback for both cores' on_firmware_offer (nullptr: no updates over
// Wi-Fi in this build, the kit answers REFUSED).
static void (*firmwareOfferHook())(deck_link_t*, const agentsdeck_link_v1_FirmwareOffer*) {
#if DECK_LINK_HAS_TLS13
  return firmwareOffer;
#else
  return nullptr;
#endif
}

}  // namespace net_link

#endif  // ARDUINO
