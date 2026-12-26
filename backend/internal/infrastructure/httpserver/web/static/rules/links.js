// How a board reaches this computer: USB, Wi-Fi and Bluetooth, each with
// its state. Pure, no DOM.

export const VIA = { usb: 'USB', wifi: 'Wi-Fi', bluetooth: 'Bluetooth', network: 'Network' };
export const VIA_ICON = { usb: 'usb', wifi: 'wifi', bluetooth: 'bluetooth', network: 'wifi' };
export const LANE_STATE = { 'in use': ['on', 'in use'], 'standing by': ['sb', 'standby'], connecting: ['wait', 'connecting'], 'not used': ['off', 'off'], off: ['off', 'off'], 'not connected': ['off', 'off'] };

// linkStates: USB, Wi-Fi and Bluetooth for a board, each as [kind, word, sub].
export function linkStates(d) {
  const ups = d.uplinks || [];
  const up = (via) => ups.find((u) => u.via === via);
  const state = (u) => LANE_STATE[u?.state] || ['off', 'off'];
  const out = {};
  const usb = up('usb');
  out.usb = [...(usb ? state(usb) : d.connection === 'usb' ? ['on', 'in use'] : ['off', 'unplugged']), d.connection === 'usb' ? (d.port || '').replace(/^.*\//, '') : null];
  if (d.canWifi !== false || d.wifi) {
    const w = up('wifi');
    out.wifi = [...(w ? state(w) : d.connection === 'wifi' ? ['on', 'in use'] : d.wifi?.ssid ? ['sb', 'standby'] : ['off', 'not set']), d.wifi?.ssid || (d.canWifi === false ? 'no Wi-Fi' : null)];
  }
  if (d.hasBluetooth) {
    const b = up('bluetooth');
    out.bluetooth = [...(b ? state(b) : d.bluetooth ? ['sb', 'standby'] : ['off', 'not linked']), d.bluetooth && d.bleState && d.bleState !== 'paired' ? d.bleState : null];
  }
  if (!d.online) for (const k of Object.keys(out)) out[k] = ['off', k === 'usb' ? 'unplugged' : 'off', out[k][2]];
  return out;
}
