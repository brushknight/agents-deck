package viewpass

import (
	"sort"
	"strings"
)

// What a view can read, by name: never a path, so there is none to tamper
// with. Each name has a shape, the fields a viewing machine gets. A field
// that isn't in the shape is left out on the machine viewed, so a new
// field of a read stays there until someone adds it here.
//
// A shape is a list of field names. A bare name lets the value through;
// name{...} is an object with its own shape; name[...] is a list of
// objects of that shape.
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
			startedAt updatedAt lastActive lastPrompt lastAnswer lastAnswerAt results
			activity{detail tool} context{used window} tokens{cacheRead cacheWrite input output}
			subagents[id title tool type]
			waiting{id kind title detail context options[key label primary selected]}
			pet{name stage level levelFrom nextAt ate hearts mood ready hatchedAt hat{color shape}}]
		limits[tool account plan level asOf source windows[id label minutes model used resetsAt level hit reset hidden]]
		magic{role arrive leave taken} notices[kind count since]`,
	"map":      `center{x y} zoom nodes[id x y] lines traffic[from to count1h last]`,
	"accounts": `accounts[name color default]`,
	"machines": `machines[name color version reachable awaySince rttMs oneWay waiting]`,

	"system": `version platform install started boards{online total pending} ports{new} update{state version}
		firmware_updates configProblem tmuxProblem clockProblem feedProblem folderProblem workspaceProblems`,
	"settings": `startAtLogin loginKind loginNote trayAtLogin notifications sound restore sessions usageEverySession
		updates pets petFirstLevel petStep stuckAfterMinutes countMessages network networkRunning configProblem
		magic{on giver receiver giverLeave giverArrive receiverArrive receiverLeave}
		cpuGuard{on limit for hold slow schedule} wifi{ssid} cli{installed} onAway startOn startByTag startRules`,
	"update":   `state current version notes error message install mode checked releaseKey`,
	"agents":   `tools[id name found on agents state note] accounts[name color default agents costUsd] colors`,
	"projects": `canStart tools projects[id name folders[machine folder] folder tool account hat tags elsewhere aliases]`,
	"devices": `devices[id name kind scope state online connection lastSeen created type board model firmware chip status]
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
// sorted ("*" for a read let through whole, "" for a name that is no
// read). A test compares it with the fields of the read's Go type.
func Shape(what string) string {
	s, ok := parsed[what]
	if !ok {
		return ""
	}
	return s.String()
}

func (s *shape) String() string {
	if s.all {
		return "*"
	}
	names := make([]string, 0, len(s.keys))
	for name := range s.keys {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		switch k := s.keys[name]; {
		case k.all:
			parts = append(parts, name)
		case k.list:
			parts = append(parts, name+"["+k.String()+"]")
		default:
			parts = append(parts, name+"{"+k.String()+"}")
		}
	}
	return strings.Join(parts, " ")
}

// shape is a parsed shape: all lets the whole value through; else keys
// names the fields that stay, each with its own shape.
type shape struct {
	all  bool
	list bool // written name[...]: a list of objects (Trim takes either)
	keys map[string]*shape
}

var whole = &shape{all: true}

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
	if len(toks) == 1 && toks[0] == "*" {
		return whole
	}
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
		s.keys[name] = whole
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
// object or a list of objects, and drops any other value, so a field that
// changed its type sends nothing rather than something unchecked.
func trimField(s *shape, v any, home string) (any, bool) {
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
