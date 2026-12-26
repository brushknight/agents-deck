package attach

import (
	"fmt"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/panes"
	rule "github.com/brushknight/agents-deck/backend/internal/domain/attach"
)

// Render is what a terminal is sent to show a screen: from the top left,
// each line with its colours ended and the rest of the line cleared, the
// rest of the terminal cleared, and the cursor where the agent's is. A line
// never holds the escape that moves the cursor elsewhere: each one is drawn
// on its own row.
func Render(s panes.Screen) []byte {
	var b strings.Builder
	b.WriteString("\x1b[?25l\x1b[H")
	for i, l := range s.Lines {
		if i > 0 {
			b.WriteString("\r\n")
		}
		b.WriteString(sanitize(l))
		b.WriteString("\x1b[0m\x1b[K")
	}
	b.WriteString("\x1b[J")
	fmt.Fprintf(&b, "\x1b[%d;%dH\x1b[?25h", s.CursorY+1, s.CursorX+1)
	return []byte(b.String())
}

// sanitize keeps a line from moving the cursor or changing the terminal:
// carriage returns, newlines and other control bytes other than ESC and
// tab go. Colour escapes (CSI ... m) and links (OSC 8) are kept; other
// escape sequences are dropped, so a screen from another machine can't
// retitle, resize or reprogram this terminal.
func sanitize(l string) string {
	var b strings.Builder
	for i := 0; i < len(l); {
		c := l[i]
		if c == 0x1b {
			n := rule.EscLen(l[i:])
			seq := l[i : i+n]
			if keepEscape(seq) {
				b.WriteString(seq)
			}
			i += n
			continue
		}
		if c < 0x20 && c != '\t' || c == 0x7f {
			i++
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

// keepEscape: a colour (CSI with digits and ";" then m) or a link (OSC 8).
func keepEscape(seq string) bool {
	if strings.HasPrefix(seq, "\x1b[") && strings.HasSuffix(seq, "m") {
		return strings.Trim(seq[2:len(seq)-1], "0123456789;:") == ""
	}
	return strings.HasPrefix(seq, "\x1b]8;")
}
