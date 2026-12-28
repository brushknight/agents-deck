// Package viewpass holds the rules for viewing another machine of the
// workspace: the view password a machine's owner sets on it, the proof a
// viewing machine makes from that password, and the lock that follows
// wrong passwords. Plain Go: the caller passes the time and the random
// bytes.
//
// The password is an extra gate on top of the machines' link (TLS 1.3 and a
// device certificate on /node/v1). It replaces nothing.
package viewpass

import "time"

// The defaults, all in this file so one of them is changed in one place.
const (
	// MinLength is the shortest view password, in characters.
	MinLength = 12
	// MaxLength keeps a body small; a passphrase is far below it.
	MaxLength = 256
	// Iterations is the PBKDF2-HMAC-SHA256 round count of a new password.
	Iterations = 600_000
	// MinIterations and MaxIterations are what a viewing machine accepts
	// from a target: fewer would make a guess cheap, more would keep the
	// viewer's CPU busy for a machine that asks for it.
	MinIterations = 100_000
	MaxIterations = 5_000_000
	// SaltBytes and NonceBytes are the lengths of the random parts.
	SaltBytes  = 16
	NonceBytes = 24

	// ReadOnly: a view reads, and changes nothing on the machine viewed.
	ReadOnly = true
	// IdleTime ends a view that read nothing for so long; MaxLife ends it
	// however busy it was. Then the password is asked again.
	IdleTime = 15 * time.Minute
	MaxLife  = 60 * time.Minute
	// MaxSessions is how many machines may view one machine at a time (one
	// view each).
	MaxSessions = 4

	// MaxTries wrong passwords lock a viewing machine out for FirstLock.
	// Each lock after that is twice the last, up to MaxLock. After
	// QuietTime without a wrong password the next lock is FirstLock again.
	MaxTries  = 5
	FirstLock = 15 * time.Minute
	MaxLock   = 24 * time.Hour
	QuietTime = 24 * time.Hour

	// ChallengeTTL is how long a started check may take; MaxChallenges how
	// many a viewing machine may have open.
	ChallengeTTL  = 60 * time.Second
	MaxChallenges = 3
)
