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
	// viewer's CPU busy for a machine that asks for it. The floor is what
	// every machine keeps its own verifier at: a target that asks for less
	// is not one this version made, and a later version only raises it.
	MinIterations = Iterations
	MaxIterations = 5_000_000
	// SaltBytes is the length of a salt, exactly: a viewing machine makes
	// no proof for a salt of another size. NonceBytes is the shortest
	// nonce.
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
	// Each lock after that is twice the last, up to MaxLock. So one
	// machine gets about 40 guesses on its first day and MaxTries a day
	// after that.
	//
	// Only time takes any of it back, and slowly: for each HalfLife
	// without a wrong password, the wrong passwords counted and the locks
	// in a row are halved. A right password changes nothing, and neither
	// does a new one. Waiting is never worth it: a machine that waits a
	// week guesses less in a month than one that doesn't.
	MaxTries  = 5
	FirstLock = 15 * time.Minute
	MaxLock   = 24 * time.Hour
	HalfLife  = 7 * 24 * time.Hour

	// TotalTries wrong passwords within TotalWindow, from all viewing
	// machines together, lock viewing for every machine: for
	// FirstTotalLock, then twice as long each time, up to MaxLock, with
	// the same HalfLife. New machine names are cheap for a member of the
	// workspace, and each would otherwise bring MaxTries fresh guesses.
	// One machine alone stays under it: its own locks let it make 15
	// wrong tries in its first hour, and fewer in every hour after.
	TotalTries     = 20
	TotalWindow    = time.Hour
	FirstTotalLock = time.Hour
	// DayTries within DayWindow lock viewing for every machine too: the
	// slower count, for guesses kept just under TotalTries an hour (19 an
	// hour under new names would be 456 a day). One machine alone stays
	// under this one as well: its own locks let it make about 40 wrong
	// tries in its first day. Two names guessing flat out reach it.
	DayTries  = 50
	DayWindow = 24 * time.Hour

	// ResetWarning is how long a machine tells its owner that its view
	// password was set without the one before it: by a reset, or as the
	// first one, which turned viewing on.
	ResetWarning = 24 * time.Hour

	// ChallengeTTL is how long a started check may take; MaxChallenges how
	// many a viewing machine may have open.
	ChallengeTTL  = 60 * time.Second
	MaxChallenges = 3
)
