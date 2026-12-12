// Package device holds the rules for what is paired with the deck.
package device

import "errors"

// CheckWifi: an SSID of 1 to 32 bytes; a WPA passphrase of 8 to 63
// characters, 64 hex digits, or "" for an open network.
func CheckWifi(ssid, password string) error {
	if ssid == "" || len(ssid) > 32 {
		return errors.New("the network name (SSID) must be 1 to 32 bytes")
	}
	switch n := len(password); {
	case n == 0, n >= 8 && n <= 63:
	case n == 64 && isHex(password):
	default:
		return errors.New("a Wi-Fi password has 8 to 63 characters (or 64 hex digits); leave it empty for an open network")
	}
	return nil
}

func isHex(s string) bool {
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}
