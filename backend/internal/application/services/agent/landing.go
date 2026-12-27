package agent

import (
	"sync"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
)

// Landing is the repositories a handover is putting an agent in now (by
// folder key, Lifecycle.FolderKey): from the check right before git
// touches the folder until the agent runs. No agent starts in one of them
// meanwhile, by any path (a start, a resume, a restore, a restart, a
// start another machine asked for), so nothing works in the folder while
// git moves it.
type Landing struct {
	mu   sync.Mutex
	keys map[string]bool
}

// ErrLanding: a start refused while a handover lands in its repository.
var ErrLanding = apperrors.Refuse(409, "a handover is landing in this repository: try again in a minute")

// Hold takes key for a handover; false when another holds it. release
// lets it go.
func (l *Landing) Hold(key string) (release func(), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.keys == nil {
		l.keys = map[string]bool{}
	}
	if l.keys[key] {
		return nil, false
	}
	l.keys[key] = true
	return func() { l.mu.Lock(); delete(l.keys, key); l.mu.Unlock() }, true
}

// Held: a handover holds key now.
func (l *Landing) Held(key string) bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.keys[key]
}

// landing refuses a start in folder while a handover lands in its
// repository.
func (d *Lifecycle) landing(folder string) error {
	if d.Landing == nil || folder == "" {
		return nil
	}
	key := folder
	if d.FolderKey != nil {
		key = d.FolderKey(folder)
	}
	if d.Landing.Held(key) {
		return ErrLanding
	}
	return nil
}
