// Package agentlock lets one action at a time reach an agent: a prompt, an
// answer, an interrupt or a restart, whichever surface sent it (the web API,
// MCP, Telegram, a board, the queue). The check that the agent can take the
// action and the keys that carry it out happen under the same lock, so two
// senders never interleave their keys or both act on the same state.
package agentlock

import (
	"context"
	"sync"
)

// Locks holds one lock per agent. The zero value is ready to use.
type Locks struct {
	mu sync.Mutex
	m  map[string]*lock
}

type lock struct {
	held  chan struct{} // one slot: full while someone holds the agent
	users int           // holders and waiters; the entry goes when it drops to 0
}

// Lock waits until no other action holds the agent, then holds it until
// the returned function is called (once).
func (l *Locks) Lock(id string) (unlock func()) {
	unlock, _ = l.LockContext(context.Background(), id)
	return unlock
}

// LockContext is Lock that gives up when ctx ends (the caller went away, or
// a deadline): it then returns ctx's error and holds nothing.
func (l *Locks) LockContext(ctx context.Context, id string) (unlock func(), err error) {
	l.mu.Lock()
	if l.m == nil {
		l.m = map[string]*lock{}
	}
	k := l.m[id]
	if k == nil {
		k = &lock{held: make(chan struct{}, 1)}
		l.m[id] = k
	}
	k.users++
	l.mu.Unlock()
	select {
	case k.held <- struct{}{}:
	case <-ctx.Done():
		l.leave(id, k)
		return func() {}, ctx.Err()
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			<-k.held
			l.leave(id, k)
		})
	}, nil
}

func (l *Locks) leave(id string, k *lock) {
	l.mu.Lock()
	if k.users--; k.users == 0 {
		delete(l.m, id)
	}
	l.mu.Unlock()
}

// held is how many agents have a holder or a waiter (tests).
func (l *Locks) held() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.m)
}
