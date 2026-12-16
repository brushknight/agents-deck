// Package clilink is the port for the agentctl command in terminals: the
// link to this agentctl the service can put in my PATH folder, or take
// out. The adapter is infrastructure/clilink.
package clilink

import "errors"

// State: whether the agentctl command is there for terminals.
type State struct {
	Installed bool   `json:"installed"`
	Path      string `json:"path,omitempty"`
	CanChange bool   `json:"canChange"` // this service can add or remove its link
}

// Link is the agentctl command's link.
type Link interface {
	State() State
	// Set adds the link (on) or takes it out. It never removes a file it
	// didn't make: ErrNotHere when this service can't change it, an
	// *InTheWay when another file is there.
	Set(on bool) error
}

// ErrNotHere: the installer put agentctl in place; this service can't
// change it.
var ErrNotHere = errors.New("the installer put agentctl in place; it can't be changed from here")

// InTheWay: another file has the link's place, and it stays.
type InTheWay struct{ Reason string }

func (e *InTheWay) Error() string { return e.Reason }
