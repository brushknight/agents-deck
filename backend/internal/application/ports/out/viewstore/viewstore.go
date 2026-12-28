// Package viewstore is the port for what a machine keeps about being
// viewed by the other machines of its workspace: the verifier of its view
// password, and the wrong passwords each viewing machine sent. The adapter
// is infrastructure/viewstore (two files in the data folder).
package viewstore

import "github.com/brushknight/agents-deck/backend/internal/domain/viewpass"

// Store keeps the verifier and the wrong passwords.
//
// Neither read ever changes a file. A file that can't be read, or that was
// read and isn't what it should be, stays where it is: these two decide
// who may look at this machine, and a read that set them aside would turn
// one bad moment (too many open files) into "no lock" or "no password".
// The caller fails closed on the error instead.
type Store interface {
	// Verifier is the kept verifier; ok is false when there is none. A file
	// that can't be read, or isn't a verifier, is no verifier, with the
	// error that says why: viewing is then off, never open, and the file
	// is left as it is.
	Verifier() (v viewpass.Verifier, ok bool, err error)
	SaveVerifier(viewpass.Verifier) error
	// ClearVerifier forgets the verifier. None kept is no error.
	ClearVerifier() error
	// Attempts are the wrong passwords kept: by viewing machine, and across
	// all of them. No file yet is none, and no error. An error means they
	// can't be known now: the caller treats every machine as locked out,
	// asks again later, and must not save over the file meanwhile.
	Attempts() (viewpass.Tries, error)
	SaveAttempts(viewpass.Tries) error
}
