package repository

// ConfigRepository is config.json, the deck's settings, with one owner in
// the process: every edit takes the same lock, reads the whole file, changes
// it and writes it back, so no edit undoes another's, and keys no one here
// knows stay as they are.
//
// A process that started on a broken file keeps it broken: readers get their
// defaults and every edit is refused, so nothing is half read from it and
// nothing writes over it.
//
// The adapter is configfile.File (configfile.At gives the one for a path).
type ConfigRepository interface {
	// Read is every key the file holds. A missing file reads as empty, and
	// so does a broken one.
	Read() map[string]any
	// Broken is why the process started on a broken file, or nil.
	Broken() error
	// Edit lets fn change the keys and writes the file back, under the
	// lock. An error from fn, or a broken file, leaves the file as it is.
	Edit(fn func(cfg map[string]any) error) error
}
