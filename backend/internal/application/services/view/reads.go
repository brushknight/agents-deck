package view

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
)

// Reader answers one of the reads a view can make (viewpass.Reads), as
// this machine's own dashboard would get it: the JSON of the answer. It
// only reads. The service cuts the answer to the read's shape before it
// leaves this machine, so the reader need not.
type Reader func(ctx context.Context, what string) ([]byte, error)

// ErrNoRead: the name is not one a view can read.
var ErrNoRead = errors.New("a view can't read that")

// UnreadError: this machine couldn't answer a read a view may make (it has
// no such part, or the read failed).
type UnreadError struct {
	What string
	Err  error
}

func (e *UnreadError) Error() string { return e.What + " can't be read now: " + e.Err.Error() }
func (e *UnreadError) Unwrap() error { return e.Err }

// Read is one read of this machine for from's open view: the answer as
// JSON, with only the fields of the read's shape (viewpass.Trim). The name
// is checked before anything is read, and the view before that. The first
// read of each name in a view gets a line in the audit log; a view that
// polls would otherwise fill it.
func (s *Service) Read(ctx context.Context, from Viewer, token, what string) ([]byte, error) {
	s.mu.Lock()
	sess, err := s.check(from, token, s.now())
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if !viewpass.CanRead(what) || s.Reader == nil {
		s.mu.Unlock()
		return nil, ErrNoRead
	}
	if !sess.read[what] {
		sess.read[what] = true
		s.audit(from.Name, "view-read "+what, 200, "asked by "+sess.by)
	}
	read, home := s.Reader, s.Home
	s.mu.Unlock()

	raw, err := read(ctx, what)
	if err != nil {
		return nil, &UnreadError{What: what, Err: err}
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, &UnreadError{What: what, Err: errors.New("its answer isn't JSON")}
	}
	out, err := json.Marshal(viewpass.Trim(what, v, home))
	if err != nil {
		return nil, &UnreadError{What: what, Err: err}
	}
	return out, nil
}
