// Package serialports is the port for the USB serial ports the deck can see:
// what a listing says about each one, and the listing itself. The adapter is
// internal/infrastructure/serial (serial.List); demo mode uses serial.DemoList.
package serialports

// Info describes a serial port as the system lists it. Listing never opens
// the port.
type Info struct {
	Path     string // /dev/cu.usbmodem1101, /dev/ttyACM0, COM5
	VID, PID string // lower-case hex, 4 digits, "" when unknown
	Serial   string
	Product  string
	Likely   string // "esp32-usb" (Espressif native USB), "ch340", "cp210x", "ftdi", "" = not a likely board
}

// List enumerates the serial ports, sorted by path. It never opens a port.
type List func() ([]Info, error)

// LikelyName is Info.Likely in words, for people.
func LikelyName(likely string) string {
	return map[string]string{
		"esp32-usb": "ESP32 native USB",
		"ch340":     "CH340/CH9102 USB serial",
		"cp210x":    "CP210x USB serial",
		"ftdi":      "FTDI USB serial",
	}[likely]
}
