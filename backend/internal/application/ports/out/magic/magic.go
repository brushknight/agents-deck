// Package magic is the port for the magic trick's state: which device gives,
// which receives, and which agents the receiver holds.
package magic

// Stash keeps what the receiver holds and what the giver shows.
type Stash interface {
	// Settings: whether the trick is on, and the giver's and receiver's
	// device names.
	Settings() (on bool, giver, receiver string)
	// Hold makes holder the one holding ids (none: nothing is held). It says
	// whether anything changed.
	Hold(holder string, ids []string) bool
	// GiverShows is what a take takes: the agents the giver last said it
	// shows, still on the deck; before it said anything, the first page.
	GiverShows() []string
	// Shows notes the agents the giver shows now.
	Shows(ids []string)
	// Expire starts, once, the watch that gives the agents back when the
	// receiver goes quiet.
	Expire()
}
