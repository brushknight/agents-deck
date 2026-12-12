// Package access says who is asking and what they may do: the scope a
// device, token or chat holds, the surface a request came in on, and the
// caller itself.
package access

import "errors"

// Scope is what a caller may do: view < act < admin.
type Scope string

const (
	View  Scope = "view"  // state and events
	Act   Scope = "act"   // also answer, focus, interrupt, move, order, hats
	Admin Scope = "admin" // also dismiss, resume, restore, add live sessions
)

func (s Scope) rank() int {
	switch s {
	case View:
		return 1
	case Act:
		return 2
	case Admin:
		return 3
	}
	return 0
}

// Allows reports whether s covers need.
func (s Scope) Allows(need Scope) bool { return s.rank() >= need.rank() && need.rank() > 0 }

// ParseScope reads a scope's name.
func ParseScope(v string) (Scope, error) {
	switch s := Scope(v); s {
	case View, Act, Admin:
		return s, nil
	}
	return "", errors.New("scope must be view, act or admin")
}

// Surface is where a request came in: on the network listener (paired
// devices, TLS) or on this computer (the unix socket, the loopback page).
type Surface int

const (
	Network Surface = iota + 1
	Local
)

func (s Surface) String() string {
	switch s {
	case Network:
		return "network"
	case Local:
		return "local"
	}
	return ""
}
