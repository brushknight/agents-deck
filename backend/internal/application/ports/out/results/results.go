// Package results is what the results service reads with: the agent's
// folder on this machine, and another machine for its own agents.
package results

import (
	"context"
	"errors"
	"fmt"

	"github.com/brushknight/agents-deck/backend/internal/domain/results"
)

// What a Folder refuses, besides the path rules (results.ErrBadPath,
// results.ErrSecret).
var (
	// ErrNoFolder: the agent's folder isn't there.
	ErrNoFolder = errors.New("the agent's folder isn't there")
	// ErrNotFile: no regular file at that path in the folder (missing, a
	// folder, a device, or a link that leads out of it).
	ErrNotFile = errors.New("no such file in the agent's folder")
	// ErrTooBig: the file is over results.MaxFile.
	ErrTooBig = fmt.Errorf("the file is over %d MB: copy it on its machine", results.MaxFile>>20)
	// ErrTooWide: the agent's folder is the home folder or the disk's root
	// (or above home): too much to read files or a diff from.
	ErrTooWide = errors.New("the agent's folder is your home folder or the disk's root: its files and diff aren't read from there")
	// ErrUnsafeRepo: git can't read this repository without running a
	// program of its own, its git folder can't be read as it is (alternates of
	// its own, objects outside its folder), or git is older than 2.44.
	ErrUnsafeRepo = errors.New("this repository's git settings could run a program, so its changes aren't read here: look on its machine")
	// ErrPathOutside: the repository (its index, or a commit's tree) lists
	// a file whose path leads outside its folder (a ".." or .git part).
	ErrPathOutside = errors.New("this repository lists a file outside its folder, so its changes aren't read here: look on its machine")
	// ErrNoRepo: the folder isn't in a git repository, so there is no diff.
	ErrNoRepo = errors.New("the agent's folder isn't in a git repository: there is no diff")
)

// Folder reads results from a folder on this machine.
type Folder interface {
	Summary(ctx context.Context, dir string) (results.Summary, error)
	Diff(ctx context.Context, dir string) (results.Diff, error)
	File(dir, rel string) (results.File, error)
}

// What a Request reads.
const (
	WhatSummary = "summary"
	WhatDiff    = "diff"
	WhatFile    = "file"
)

// Request is a read of one of another machine's agents' results, as it
// goes over the node link: who asked here and the scope they hold here
// (the other machine reads with no more than that and what it lets this
// machine do), the agent's id there, what to read, and the file's path.
type Request struct {
	By    string `json:"by"`
	Scope string `json:"scope"`
	Agent string `json:"agent"`
	What  string `json:"what"`
	Path  string `json:"path,omitempty"`
}

// Answer is the other machine's answer: one of the three, by What.
type Answer struct {
	Summary *results.Summary `json:"summary,omitempty"`
	Diff    *results.Diff    `json:"diff,omitempty"`
	File    *results.File    `json:"file,omitempty"`
}

// Remote reads another machine's agents' results.
type Remote interface {
	// RemoteOwner is the machine an id (<id>@<tag>) is on and its id
	// there; ok false for this machine's own agents.
	RemoteOwner(id string) (machine, localID string, ok bool)
	// Read sends r to machine now (a read waits for nobody: a machine out
	// of reach is an error) and gives its answer. A refusal there comes
	// back as an *apperrors.Refusal with its status.
	Read(ctx context.Context, machine string, r Request) (Answer, error)
}
