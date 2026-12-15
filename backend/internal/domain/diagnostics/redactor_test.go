package diagnostics

import "testing"

func TestClean(t *testing.T) {
	r := NewRedactor([]string{"  acme-secret ", "ab", "Kitchen", "Kitchen panel", "Grüße", "Zoë"})
	for in, want := range map[string]string{
		`2026/11/10 10:42:07 board "Kitchen panel" on /dev/cu.usbmodem1`: `2026/11/10 10:42:07 board "…" on /dev/cu.usbmodem1`,
		`KITCHEN PANEL and kitchen, ab`:                                  `<name> and <name>, ab`,
		`in /Users/someone/dev/x and ~/notes/y, see /admin/v1/system`:    `in <path> and <path>, see /admin/v1/system`,
		`ACME-SECRET at 192.0.2.4:7341 fe80::1 02:00:00:00:00:99`:        `<name> at <address> <address> <mac>`,
		`mail someone@example.com from studio.local`:                     `mail <email> from <host>`,
		`Grüße`:                        `<name>`,
		`C:\Users\someone\notes.txt`:   `<path>`,
		`GET /v1/agents/k3/answer 200`: `GET /v1/agents/k3/answer 200`,
		`met zoë and Zoë`:              `met <name> and <name>`, // a name of exactly three runes
	} {
		if got := r.Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}
