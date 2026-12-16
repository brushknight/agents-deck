package update

// Update modes: what the deck does about a new release (config.json
// "updates").
const (
	ModeNotify = "notify" // tell me
	ModeAuto   = "auto"   // install by itself
	ModeOff    = "off"    // never check
)

// ValidMode: one of the three modes.
func ValidMode(m string) bool { return m == ModeNotify || m == ModeAuto || m == ModeOff }

// ModeOf is the update mode as config.json has it: a missing or unknown
// value is ModeNotify.
func ModeOf(cfg map[string]any) string {
	if m, ok := cfg["updates"].(string); ok && ValidMode(m) {
		return m
	}
	return ModeNotify
}
