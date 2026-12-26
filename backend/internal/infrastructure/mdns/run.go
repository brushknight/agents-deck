package mdns

import (
	"context"
	"log"
	"net/netip"
	"time"
)

// Config is one deck's discovery.
type Config struct {
	Self Instance // this deck: Name, CA and Port (Addrs and TTL unused)
	// Announce: say this deck is here, and answer questions for it. Off:
	// browse only.
	Announce bool
	// Allow keeps the addresses an announcement may carry (nil: every
	// usable one of the interface). A device listener on one address
	// announces only that one.
	Allow func(netip.Addr) bool
	// Found is called for every deck an answer or announcement names,
	// this one left out, in the order they come. Addrs empty: none was
	// usable but the packet's source, which is used then.
	Found func(Instance)
	// QueryEvery is how often to ask for decks (0: a minute).
	QueryEvery time.Duration
	Logf       func(string, ...any)
}

// Run announces and browses on t until ctx ends, then says goodbye (when
// announcing) and closes t.
//
// It asks at once and a second later, then every QueryEvery and whenever
// the interfaces change; it announces the same way (RFC 6762 §8.3: twice,
// a second apart), and answers each question for decks, by multicast at
// most once a second, or by unicast to a legacy resolver (one that asks
// from a port other than 5353, RFC 6762 §6.7).
func Run(ctx context.Context, t Transport, c Config) {
	defer t.Close()
	if c.QueryEvery <= 0 {
		c.QueryEvery = time.Minute
	}
	if c.Logf == nil {
		c.Logf = log.Printf
	}
	allowed := func(local []netip.Addr) []netip.Addr {
		var out []netip.Addr
		for _, a := range local {
			if usable(a) && (c.Allow == nil || c.Allow(a)) {
				out = append(out, a)
			}
		}
		return out
	}
	announce := func(ttlSec uint32) {
		if c.Announce {
			t.Multicast(func(local []netip.Addr) []byte { return announcement(c.Self, allowed(local), ttlSec, 0, nil) })
		}
	}
	ask := func() { t.Multicast(func([]netip.Addr) []byte { return query() }) }
	round := func() { announce(ttl); ask() }

	round()
	again := time.NewTimer(time.Second) // the second of each pair
	defer again.Stop()
	every := time.NewTicker(c.QueryEvery)
	defer every.Stop()
	var lastAnswer time.Time
	for {
		select {
		case <-ctx.Done():
			announce(0) // goodbye: the others forget this deck now, not in 2 minutes
			return
		case <-again.C:
			round()
		case <-every.C:
			ask()
		case <-t.Changed():
			round()
			again.Reset(time.Second)
		case p, ok := <-t.Packets():
			if !ok {
				return
			}
			m, err := unpack(p.Data)
			if err != nil {
				continue
			}
			if c.Announce && asksForDecks(m, c.Self.Name) {
				if p.From.Port() != Port { // a legacy resolver: unicast, the query's id and question, short TTL
					if b := announcement(c.Self, allowed(p.Local), 10, m.id, m.questions); b != nil {
						t.Unicast(b, p.From)
					}
				} else if time.Since(lastAnswer) >= time.Second {
					lastAnswer = time.Now()
					announce(ttl)
				}
				continue
			}
			for _, in := range instances(m) {
				if in.Name == c.Self.Name && in.CA == c.Self.CA {
					continue // this deck, heard on another interface
				}
				if len(in.Addrs) == 0 && usable(p.From.Addr()) {
					in.Addrs = []netip.Addr{p.From.Addr()}
				}
				if c.Found != nil {
					c.Found(in)
				}
			}
		}
	}
}
