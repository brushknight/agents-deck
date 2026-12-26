package attach

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/panes"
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

// sanitize keeps a line from moving the cursor or changing the terminal.
// Only two escape sequences pass, each read strictly: a colour (ESC [
// digits, ";" and ":" m) and a link (ESC ] 8 ; params ; URI, in printable
// ASCII, ended by ESC \ or BEL). Anything else that starts with ESC is
// dropped whole: an unfinished sequence, an OSC other than a link (up to
// its end, or the line's), an OSC cut short by an ESC that doesn't end it
// (the scan goes on from that ESC), a CSI with other bytes. Control characters other than tab go: C0, DEL, C1
// (U+0080 to U+009F, and the raw 8-bit bytes), and invalid UTF-8. So a
// screen from another machine can't retitle, resize, reprogram or write to
// the clipboard of this terminal.
func sanitize(l string) string {
	var b strings.Builder
	for i := 0; i < len(l); {
		c := l[i]
		switch {
		case c == 0x1b:
			n, keep := escape(l[i:])
			if keep {
				b.WriteString(l[i : i+n])
			}
			i += n
		case c == '\t' || c >= 0x20 && c < 0x7f:
			b.WriteByte(c)
			i++
		case c < 0x80: // C0, DEL
			i++
		default:
			r, size := utf8.DecodeRuneInString(l[i:])
			if !(r == utf8.RuneError && size <= 1) && !(r >= 0x80 && r <= 0x9f) {
				b.WriteString(l[i : i+size])
			}
			i += size
		}
	}
	return b.String()
}

// escape reads the escape sequence at the start of s (s[0] is ESC): how
// many bytes it takes, and whether it is one sanitize keeps.
func escape(s string) (n int, keep bool) {
	if len(s) < 2 {
		return len(s), false
	}
	switch s[1] {
	case '[':
		params := true
		for i := 2; i < len(s); i++ {
			c := s[i]
			switch {
			case c >= 0x40 && c <= 0x7e: // the final byte
				return i + 1, c == 'm' && params
			case c >= '0' && c <= '9' || c == ';' || c == ':':
			case c >= 0x20 && c <= 0x3f: // other parameter or intermediate bytes
				params = false
			default: // not part of a CSI: drop what came, go on from here
				return i, false
			}
		}
		return len(s), false
	case ']':
		printable := true
		for i := 2; i < len(s); i++ {
			c := s[i]
			switch {
			case c == 0x07:
				return i + 1, printable && link(s[2:i])
			case c == 0x1b:
				if i+1 < len(s) && s[i+1] == '\\' {
					return i + 2, printable && link(s[2:i])
				}
				return i, false // cut short: the ESC starts something else
			case c < 0x20 || c >= 0x7f: // not printable ASCII: no link, dropped up to its end
				printable = false
			}
		}
		return len(s), false
	}
	if s[1] < 0x20 || s[1] >= 0x7f {
		return 1, false
	}
	return 2, false
}

// link: an OSC body that is a link, 8;params;URI (params hold no ";").
func link(body string) bool {
	rest, ok := strings.CutPrefix(body, "8;")
	if !ok {
		return false
	}
	_, _, ok = strings.Cut(rest, ";")
	return ok
}
