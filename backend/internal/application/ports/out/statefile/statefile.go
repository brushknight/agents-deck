// Package statefile is the port for the deck's JSON state files
// (devices.json, mcp-tokens.json and the like). The adapter is
// filestore.JSON: it replaces a file atomically, readable by the owner only,
// and never reads a file it can't parse as an empty one.
package statefile

import "errors"

// ErrSetAside: the file could not be read, so it was moved aside and the
// caller starts without it. A read error matches it with errors.Is.
var ErrSetAside = errors.New("the file could not be read and was set aside")

// Store reads and writes JSON state files.
type Store interface {
	// ReadJSON reads the file at path into v, a pointer; fields the file
	// leaves out keep what v held. No file: an error matching
	// fs.ErrNotExist. A file that can't be read: an error matching
	// ErrSetAside, and v is untouched.
	ReadJSON(path string, v any) error
	// WriteJSON replaces the file at path with v as JSON.
	WriteJSON(path string, v any) error
}

// Files reads JSON state files and writes files as they are given, for
// files that keep a layout of their own (history.json, watched.json).
type Files interface {
	// ReadJSON is Store.ReadJSON.
	ReadJSON(path string, v any) error
	// Write replaces the file at path with data, readable by the owner only.
	Write(path string, data []byte) error
}
