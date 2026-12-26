package mdns

import (
	"context"
	"log"
	"net/netip"
	"slices"
	"time"
)

// Config is one deck's discovery.
type Config struct {
	Self Instance // this deck: Name, CA and Port (Addrs and TTL unused)
	// Announce: say this deck is here, and answer questions for it. Off:
	// browse only.
	Announce bool
	// Active says whether announcing is wanted now (nil: always): a deck
	// announces only while it is in a workspace or has an invite
	// outstanding. Looked at every ActiveEvery; when it turns on, the deck
	// announces at once, when it turns off, it says goodbye.
	Active      func() bool
	ActiveEvery time.Duration // 0: 2 seconds
	// Allow keeps the addresses an announcement may carry (nil: every
	// usable one of the interface). A device listener on one address
	// announces only that one.
	Allow func(netip.Addr) bool
	// Found is called for every deck an announcement on the link names,
	// this one left out, in the order they come. Its addresses are only
	// those on the receiving interface's link, or the packet's source.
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
// a second apart), and answers each question for decks by multicast, at
// most once a second. Only packets from the receiving interface's link
// count (onLink): a packet from anywhere else, unicast to port 5353
// included, is dropped. A question that doesn't come from port 5353 (a
// legacy resolver, RFC 6762 §6.7) gets no answer: decks don't ask that
// way, and a unicast answer to any source would make the deck a reflector.
func Run(ctx context.Context, t Transport, c Config) {
	defer t.Close()
	if c.QueryEvery <= 0 {
		c.QueryEvery = time.Minute
	}
	if c.ActiveEvery <= 0 {
		c.ActiveEvery = 2 * time.Second
	}
	if c.Logf == nil {
		c.Logf = log.Printf
	}
	active := func() bool { return c.Announce && (c.Active == nil || c.Active()) }
	allowed := func(local []netip.Addr) []netip.Addr {
		var out []netip.Addr
		for _, a := range local {
			if usable(a) && (c.Allow == nil || c.Allow(a)) {
				out = append(out, a)
			}
		}
		return out
	}
	send := func(ttlSec uint32) {
		t.Multicast(func(local []netip.Addr) []byte { return announcement(c.Self, allowed(local), ttlSec, 0, nil) })
	}
	on := active()
	announce := func() {
		if on {
			send(ttl)
		}
	}
	ask := func() { t.Multicast(func([]netip.Addr) []byte { return query() }) }
	round := func() { announce(); ask() }

	round()
	again := time.NewTimer(time.Second) // the second of each pair
	defer again.Stop()
	every := time.NewTicker(c.QueryEvery)
	defer every.Stop()
	check := time.NewTicker(c.ActiveEvery)
	defer check.Stop()
	var lastAnswer time.Time
	for {
		select {
		case <-ctx.Done():
			if on {
				send(0) // goodbye: the others forget this deck now, not in 2 minutes
			}
			return
		case <-again.C:
			round()
		case <-every.C:
			ask()
		case <-check.C:
			switch now := active(); {
			case now && !on:
				on = true
				announce()
				again.Reset(time.Second)
			case !now && on:
				on = false
				send(0)
			}
		case <-t.Changed():
			round()
			again.Reset(time.Second)
		case p, ok := <-t.Packets():
			if !ok {
				return
			}
			if !onLink(p.From.Addr(), p.Prefixes) {
				continue
			}
			m, err := unpack(p.Data)
			if err != nil {
				continue
			}
			if asksForDecks(m, c.Self.Name) {
				if on && p.From.Port() == Port && time.Since(lastAnswer) >= time.Second {
					lastAnswer = time.Now()
					announce()
				}
				continue
			}
			for _, in := range instances(m) {
				if in.Name == c.Self.Name && in.CA == c.Self.CA {
					continue // this deck, heard on another interface
				}
				in.Addrs = slices.DeleteFunc(in.Addrs, func(a netip.Addr) bool { return a != p.From.Addr() && !onLink(a, p.Prefixes) })
				in.From = p.From.Addr()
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

// onLink: a is inside one of the interface's prefixes.
func onLink(a netip.Addr, prefixes []netip.Prefix) bool {
	a = a.Unmap().WithZone("")
	for _, p := range prefixes {
		if p.Contains(a) {
			return true
		}
	}
	return false
}
