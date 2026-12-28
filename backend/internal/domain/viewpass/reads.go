package viewpass

import (
	"sort"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/results"
)

// What a view can read, by name: never a path, so there is none to tamper
// with. Each name has a shape, the fields a viewing machine gets. A field
// that isn't in the shape is left out on the machine viewed, so a new
// field of a read stays there until someone adds it here.
//
// A shape is a list of field names. A bare name is a plain value: a text,
// a number, a yes/no, or nothing. An object or a list under a bare name is
// dropped, so a field can't change its type on the way. name{...} is an
// object with its own shape; name[...] is a list of objects of that shape.
// name* is the rare field whose value is let through as it is: a list of
// texts, a list of pairs, a map of texts.
//
// The same shapes are used twice: on the machine viewed, before a read
// leaves it (the fields it doesn't list stay there), and again on the
// viewing machine, on what came (Clean), so a machine that sends more
// than its shape shows none of it. No read is let through whole. The
// first four are the reads of the web API (/v1), which any paired device
// with view scope gets already; their shapes list every field of their
// types, and a test in httpserver/server keeps them in step.
//
// Left out on purpose, in every shape: anything kept in the Keychain or
// under keys/, token hashes and marks, certificates, pairing codes, and
// the paths of files and serial ports.
var shapes = map[string]string{
	"state": `server{name time version}
		agents[id title aiTitle tool app model modelLabel effort status statusSince stuck error{message}
			cwd folder projectFolder project{id name} branch account{color name} hat{auto color shape}
			machine machineTag machineColor reachable outUntil external lost resumable attached focused
			slot attentionSlot rank unseen queued turns costUsd cpu slowed slowedByYou
			startedAt updatedAt lastActive lastPrompt lastAnswer lastAnswerAt results*
			activity{detail tool} context{used window} tokens{cacheRead cacheWrite input output}
			subagents[id title tool type]
			waiting{id kind title detail context options[key label primary selected]}
			pet{name stage level levelFrom nextAt ate hearts mood ready hatchedAt hat{color shape}}]
		limits[tool account plan level asOf source windows[id label minutes model used resetsAt level hit reset hidden]]
		magic{role arrive leave taken} notices[kind count since]`,
	"map":      `center{x y} zoom nodes[id x y] lines* traffic[from to count1h last]`,
	"accounts": `accounts[name color default]`,
	"machines": `machines[name color version reachable awaySince rttMs oneWay waiting]`,

	"system": `version platform install started boards{online total pending} ports{new} update{state version}
		firmware_updates configProblem tmuxProblem clockProblem feedProblem folderProblem workspaceProblems[detail fix]`,
	"settings": `startAtLogin loginKind loginNote trayAtLogin notifications sound restore sessions usageEverySession
		updates pets petFirstLevel petStep stuckAfterMinutes countMessages network networkRunning configProblem
		magic{on giver receiver giverLeave giverArrive receiverArrive receiverLeave}
		cpuGuard{on limit for hold slow schedule{on blocks[days* from to limit]}} wifi{ssid} cli{installed}
		onAway startOn startByTag* startRules[rule tag machine by at confirmed unknown note]`,
	"update": `state current version notes error message install mode checked releaseKey`,
	"agents": `tools[id name found on agents state note] accounts[name color default agents costUsd] colors*`,
	"projects": `canStart tools* projects[id name folders* folder tool account hat{shape color} tags*
		elsewhere[machine folder] aliases*]`,
	"devices": `devices[id name kind scope state online connection lastSeen created type board model firmware chip status{state text latest how ready note source}]
		ota releaseKey latest`,
	"ports": `ports[id vid pid likely likelyName state registered]`,
	"mcp":   `tokens[name scope created lastUsed revoked revokedAt revokedBy]`,
}

// Reads are the names a view can read, sorted.
func Reads() []string {
	out := make([]string, 0, len(shapes))
	for name := range shapes {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// CanRead says whether what is one of them.
func CanRead(what string) bool {
	_, ok := shapes[what]
	return ok
}

// Shape is the shape of the read what, written in one line with its fields
// sorted ("" for a name that is no read). A test compares it with the fields of the read's Go type.
func Shape(what string) string {
	s, ok := parsed[what]
	if !ok {
		return ""
	}
	return s.String()
}

func (s *shape) String() string {
	names := make([]string, 0, len(s.keys))
	for name := range s.keys {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		switch k := s.keys[name]; {
		case k.plain:
			parts = append(parts, name)
		case k.all:
			parts = append(parts, name+"*")
		case k.list:
			parts = append(parts, name+"["+k.String()+"]")
		default:
			parts = append(parts, name+"{"+k.String()+"}")
		}
	}
	return strings.Join(parts, " ")
}

// shape is a parsed shape: plain takes a plain value and nothing else;
// all lets the whole value through; else keys names the fields that stay,
// each with its own shape.
type shape struct {
	plain bool
	all   bool
	list  bool // written name[...]: a list of objects (Trim takes either)
	keys  map[string]*shape
}

var (
	whole = &shape{all: true}
	plain = &shape{plain: true}
)

// isPlain says whether v, a decoded JSON value, is a text, a number, a
// yes/no or nothing.
func isPlain(v any) bool {
	switch v.(type) {
	case map[string]any, []any:
		return false
	}
	return true
}

var parsed = func() map[string]*shape {
	m := map[string]*shape{}
	for name, text := range shapes {
		m[name] = parseShape(text)
	}
	return m
}()

// parseShape reads a shape. The shapes are this file's own, so one that
// doesn't parse is a mistake here: it panics when the package loads, and
// every test fails.
func parseShape(text string) *shape {
	toks := tokens(text)
	s, rest := parseFields(toks)
	if len(rest) != 0 {
		panic("viewpass: a shape closes a bracket it didn't open: " + text)
	}
	return s
}

func tokens(text string) []string {
	for _, b := range []string{"{", "}", "[", "]"} {
		text = strings.ReplaceAll(text, b, " "+b+" ")
	}
	return strings.Fields(text)
}

func parseFields(toks []string) (*shape, []string) {
	s := &shape{keys: map[string]*shape{}}
	for len(toks) > 0 {
		name := toks[0]
		if name == "}" || name == "]" {
			return s, toks
		}
		toks = toks[1:]
		if len(toks) > 0 && (toks[0] == "{" || toks[0] == "[") {
			closer := map[string]string{"{": "}", "[": "]"}[toks[0]]
			inner, rest := parseFields(toks[1:])
			if len(rest) == 0 || rest[0] != closer {
				panic("viewpass: a shape leaves " + name + " open")
			}
			inner.list = closer == "]"
			s.keys[name], toks = inner, rest[1:]
			continue
		}
		if open, ok := strings.CutSuffix(name, "*"); ok {
			s.keys[open] = whole
			continue
		}
		s.keys[name] = plain
	}
	return s, nil
}

// Trim is v, a read's answer as decoded JSON, cut to the shape of what:
// every field the shape doesn't name is gone, at every depth. In what
// stays, home (the viewed machine's home folder) at the start of a text is
// written "~", so a path doesn't give the user's name away. A read that
// isn't one of Reads gives nil.
func Trim(what string, v any, home string) any {
	s, ok := parsed[what]
	if !ok {
		return nil
	}
	return trim(s, v, home)
}

func trim(s *shape, v any, home string) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, val := range x {
			switch {
			case s.all:
				out[k] = trim(s, val, home)
			case s.keys[k] != nil:
				if t, keep := trimField(s.keys[k], val, home); keep {
					out[k] = t
				}
			}
		}
		return out
	case []any:
		out := make([]any, 0, len(x))
		for _, val := range x {
			if t, keep := trimField(s, val, home); keep {
				out = append(out, t)
			}
		}
		return out
	case string:
		return tilde(x, home)
	}
	return v
}

// trimField is trim for a field's value: a shape with fields takes an
// object or a list of objects, a plain one a plain value, and each drops
// any other value, so a field that changed its type sends nothing rather
// than something unchecked.
func trimField(s *shape, v any, home string) (any, bool) {
	if s.plain {
		if !isPlain(v) {
			return nil, false
		}
		return trim(s, v, home), true
	}
	if !s.all {
		switch v.(type) {
		case map[string]any, []any, nil:
		default:
			return nil, false
		}
	}
	return trim(s, v, home), true
}

// tilde writes home at the start of s, or after a space or a quote in it,
// as "~".
func tilde(s, home string) string {
	if len(home) < 2 || !strings.Contains(s, home) {
		return s
	}
	return strings.ReplaceAll(s, home, "~")
}

// What the viewing machine lets through of a read it got (Clean). The
// machine viewed is another machine: it knows its own password and holds
// its own CA, so what it sends is not to be trusted more than its shape.
const (
	// MaxText is the longest text of a read, in bytes; the rest is cut.
	MaxText = 64 << 10
	// MaxItems is the most entries of one list, and of one object where
	// the shape lets a value through whole; the rest is dropped.
	MaxItems = 2000
	// MaxDepth is how deep a value let through whole may nest; deeper
	// parts are dropped.
	MaxDepth = 6
	// MaxName is the longest field name inside a value let through whole.
	MaxName = 128
)

// Clean is v, a read's answer as another machine sent it, made fit to
// show: cut to the shape of what (the same list of fields the other
// machine was to cut it to, so a field it added on its own is gone here),
// every text without control characters, escape sequences, invalid UTF-8
// and the characters that turn the reading direction around, and no text,
// list or nesting over the limits above. A read that isn't one of Reads
// gives nil.
func Clean(what string, v any) any {
	s, ok := parsed[what]
	if !ok {
		return nil
	}
	return clean(s, v, 0)
}

func clean(s *shape, v any, depth int) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		if s.all {
			if depth >= MaxDepth {
				return out
			}
			// A value let through whole: its own field names are the other
			// machine's words too. In a fixed order, so the cap drops the
			// same fields every time.
			names := make([]string, 0, len(x))
			for k := range x {
				names = append(names, k)
			}
			sort.Strings(names)
			for _, k := range names {
				if len(out) >= MaxItems {
					break
				}
				if name := CleanText(k, MaxName); name != "" {
					out[name] = clean(s, x[k], depth+1)
				}
			}
			return out
		}
		for k, val := range x {
			if sub := s.keys[k]; sub != nil {
				if t, keep := cleanField(sub, val); keep {
					out[k] = t
				}
			}
		}
		return out
	case []any:
		if s.all && depth >= MaxDepth {
			return []any{}
		}
		out := make([]any, 0, min(len(x), MaxItems))
		for _, val := range x {
			if len(out) >= MaxItems {
				break
			}
			if s.all {
				out = append(out, clean(s, val, depth+1))
			} else if t, keep := cleanField(s, val); keep {
				out = append(out, t)
			}
		}
		return out
	case string:
		return CleanText(x, MaxText)
	}
	return v
}

// cleanField is clean for a field's value, with trimField's rule: a shape
// with fields takes an object or a list of objects, a plain one a text, a
// number, a yes/no or nothing, and each drops anything else. So the
// dashboard never gets an object where its type has a text.
func cleanField(s *shape, v any) (any, bool) {
	if s.plain {
		if !isPlain(v) {
			return nil, false
		}
		return clean(s, v, 0), true
	}
	if !s.all {
		switch v.(type) {
		case map[string]any, []any, nil:
		default:
			return nil, false
		}
	}
	return clean(s, v, 0), true
}

// CleanText is s from another machine as a screen may show it: no control
// characters and no invalid UTF-8 (results.Clean; line breaks and tabs
// stay), and none of the characters that change the reading direction or
// hide in a text, which can make a name read as another one. At most max
// bytes, cut at a whole character.
func CleanText(s string, max int) string {
	s = results.Clean(s, 0, true)
	if strings.ContainsFunc(s, unseen) {
		s = strings.Map(func(r rune) rune {
			if unseen(r) {
				return -1
			}
			return r
		}, s)
	}
	return results.Clean(s, max, true)
}

// unseen: a character that draws nothing and changes how the text around
// it reads: the direction marks, embeddings, overrides and isolates, the
// line and paragraph separators, the zero-width space, the byte order
// mark, the soft hyphen, the fillers and the tag characters. The
// zero-width joiner and non-joiner and the variation selectors stay: emoji
// and some scripts are written with them.
func unseen(r rune) bool {
	switch {
	case r == 0x061c, r == 0x180e, r == 0xfeff:
		return true
	case r == 0x200b, r == 0x200e, r == 0x200f, r >= 0x2028 && r <= 0x202e, r >= 0x2060 && r <= 0x2069:
		return true
	case r == 0x00ad, r == 0x034f, r == 0x115f, r == 0x1160, r == 0x3164, r == 0xffa0:
		return true // soft hyphen, grapheme joiner, the fillers
	case r >= 0xe0000 && r <= 0xe007f:
		return true // tag characters: text a program reads and a person doesn't see
	}
	return false
}

// Kinds lists the fields of the read what by their path ("agents.title",
// "projects.tags"), each with what its shape takes: "plain", "open" (a
// name*), "object" or "list". A test compares them with the Go types the
// reads are made of.
func Kinds(what string) map[string]string {
	out := map[string]string{}
	var walk func(s *shape, path string)
	walk = func(s *shape, path string) {
		for name, k := range s.keys {
			p := name
			if path != "" {
				p = path + "." + name
			}
			switch {
			case k.plain:
				out[p] = "plain"
			case k.all:
				out[p] = "open"
			case k.list:
				out[p] = "list"
				walk(k, p)
			default:
				out[p] = "object"
				walk(k, p)
			}
		}
	}
	if s, ok := parsed[what]; ok {
		walk(s, "")
	}
	return out
}
