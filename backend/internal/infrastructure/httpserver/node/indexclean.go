package node

// What another machine sends in its agent index is taken as data, never as
// terminal input: every text in an agent's record is cleaned on the way in
// (cleanAgent), its id must be a deck id (model.ValidID), and a machine
// keeps at most MaxRemoteAgents agents here. A machine narrowed to view can
// still push its index (that is what view shows), so these limits are what
// keep it from filling this deck or the screens.

import (
	"reflect"
	"strings"
	"unicode/utf8"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

var (
	// MaxRemoteAgents is the most agents kept for one other machine. A push
	// past it keeps the agents it has and leaves out new ones.
	MaxRemoteAgents = 1000
	// MaxRemoteText is the most bytes kept of each text in a remote agent's
	// record (a longer one is cut on a whole character).
	MaxRemoteText = 64 << 10
	// MaxRemoteBytes is the most text kept for one other machine's agents
	// in all (agentBytes). A record that would go past it is left out, and
	// the one kept before stays.
	MaxRemoteBytes = 32 << 20
)

// agentBytes is about what a record weighs here: its texts, plus a little
// for the rest.
func agentBytes(a *model.Agent) int {
	return 512 + textBytes(reflect.ValueOf(a).Elem(), 0)
}

func textBytes(v reflect.Value, depth int) int {
	if depth > 8 {
		return 0
	}
	n := 0
	switch v.Kind() {
	case reflect.String:
		n = v.Len()
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			n = textBytes(v.Elem(), depth+1)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				n += textBytes(v.Field(i), depth+1)
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			n += 16 + textBytes(v.Index(i), depth+1)
		}
	case reflect.Map:
		it := v.MapRange()
		for it.Next() {
			n += 16 + textBytes(it.Key(), depth+1) + textBytes(it.Value(), depth+1)
		}
	}
	return n
}

// cleanAgent cleans every text in a, in place: control characters go
// (C0 other than newline and tab, DEL, C1, invalid UTF-8), so no escape
// sequence reaches a terminal, and each is cut to MaxRemoteText.
func cleanAgent(a *model.Agent) {
	cleanValue(reflect.ValueOf(a).Elem(), 0)
}

func cleanValue(v reflect.Value, depth int) {
	if depth > 8 {
		return
	}
	switch v.Kind() {
	case reflect.String:
		if v.CanSet() {
			v.SetString(cleanText(v.String()))
		}
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			cleanValue(v.Elem(), depth+1)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				cleanValue(v.Field(i), depth+1)
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			cleanValue(v.Index(i), depth+1)
		}
	case reflect.Map:
		if v.IsNil() || v.Type().Key().Kind() != reflect.String {
			return
		}
		clean := reflect.MakeMapWithSize(v.Type(), v.Len())
		it := v.MapRange()
		for it.Next() {
			val := reflect.New(v.Type().Elem()).Elem()
			val.Set(it.Value())
			cleanValue(val, depth+1)
			k := reflect.New(v.Type().Key()).Elem()
			k.SetString(cleanText(it.Key().String()))
			clean.SetMapIndex(k, val)
		}
		v.Set(clean)
	}
}

// cleanText is s without control characters other than newline and tab,
// cut to MaxRemoteText bytes on a whole character.
func cleanText(s string) string {
	ok := true
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if bad(r, n) {
			ok = false
			break
		}
		i += n
	}
	if !ok {
		var b strings.Builder
		for i := 0; i < len(s); {
			r, n := utf8.DecodeRuneInString(s[i:])
			if !bad(r, n) {
				b.WriteRune(r)
			}
			i += n
		}
		s = b.String()
	}
	if len(s) > MaxRemoteText {
		n := MaxRemoteText
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		s = s[:n]
	}
	return s
}

func bad(r rune, size int) bool {
	if r == utf8.RuneError && size <= 1 {
		return true
	}
	return (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f || (r >= 0x80 && r <= 0x9f)
}

// MaxHelloText is the most bytes kept of each text in another machine's
// hello (its name, version and CA fingerprint).
const MaxHelloText = 128

// cleanHello cleans what another machine says in its hello, in place: its
// texts are shown by agentctl machines and doctor, so they lose control
// characters and are cut short; addresses go through cleanAddresses.
func cleanHello(h *Hello) {
	h.Name = shortText(h.Name, MaxHelloText)
	h.Version = shortText(h.Version, MaxHelloText)
	h.Fingerprint = shortText(h.Fingerprint, MaxHelloText)
	h.Addresses = cleanAddresses(h.Addresses)
}

// shortText is cleanText cut to n bytes on a whole character, with no
// newline or tab either: it fits on one line.
func shortText(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return -1
		}
		return r
	}, cleanText(s))
	if len(s) > n {
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		s = s[:n]
	}
	return s
}
