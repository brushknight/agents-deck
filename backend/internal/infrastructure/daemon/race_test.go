//go:build race

package daemon

// raceOn: the race detector runs the store's redaction some ten times
// slower, so time bounds are looser under it.
const raceOn = true
