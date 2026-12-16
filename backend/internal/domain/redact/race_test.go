//go:build race

package redact

// raceOn: the race detector runs these pure functions some twenty times
// slower, so the long sweeps run a sample under it.
const raceOn = true
