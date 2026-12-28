// Package viewstore is the port for what a machine keeps about being
// viewed by the other machines of its workspace: the verifier of its view
// password, and the wrong passwords each viewing machine sent. The adapter
// is infrastructure/viewstore (two files in the data folder).
package viewstore

import "github.com/brushknight/agents-deck/backend/internal/domain/viewpass"

// Store keeps the verifier and the attempts.
type Store interface {
	// Verifier is the kept verifier; ok is false when there is none. A file
	// that can't be read is no verifier, with the error that says why:
	// viewing is then off, never open.
	Verifier() (v viewpass.Verifier, ok bool, err error)
	SaveVerifier(viewpass.Verifier) error
	// ClearVerifier forgets the verifier. None kept is no error.
	ClearVerifier() error
	// Attempts are the wrong passwords, by viewing machine.
	Attempts() (map[string]viewpass.Attempts, error)
	SaveAttempts(map[string]viewpass.Attempts) error
}
