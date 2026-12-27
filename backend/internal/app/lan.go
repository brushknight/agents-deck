package app

import (
	"context"
	"log"
	"net"
	"net/netip"
	"strconv"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/mdns"
)

// lanRetryMin and lanRetryMax: how often the LAN socket is tried again
// while it can't be opened (doubling between the two).
var lanRetryMin, lanRetryMax = 5 * time.Second, 5 * time.Minute

// lanModes says what this deck does on the LAN (infrastructure/mdns):
// browse, to find the machines of its workspace again when their address
// changed, and announce itself. Neither on a demo deck, or when the device
// listener is local only (one on 127.0.0.1 or localhost: no other machine
// can reach it, so there is nothing to find or say). Otherwise it browses,
// and announces unless config.json has "lanAnnounce": false; even then only
// while this machine is in a workspace or has an invite out
// (node.Manager.InWorkspace).
func lanModes(demo bool, deviceAddr string, setting *bool) (browse, announce bool) {
	if demo {
		return false, false
	}
	h, _, err := net.SplitHostPort(deviceAddr)
	if err != nil || h == "localhost" {
		return false, false
	}
	if ip, err := netip.ParseAddr(h); err == nil && ip.IsLoopback() {
		return false, false
	}
	return true, setting == nil || *setting
}

// lanAllow is the addresses an announcement may carry for a listener on
// deviceAddr: all of them for one on every address, else only its own.
func lanAllow(deviceAddr string) func(netip.Addr) bool {
	h, _, _ := net.SplitHostPort(deviceAddr)
	ip, err := netip.ParseAddr(h)
	if h == "" || (err == nil && ip.IsUnspecified()) {
		return nil
	}
	if err != nil { // a host name: the listener is on whatever it resolves to; announce every address
		return nil
	}
	return func(a netip.Addr) bool { return a.Unmap() == ip.Unmap() }
}

// startLAN runs LAN discovery for n while the deck runs (lanModes decides
// whether). What it finds goes to n.LANFound.
func startLAN(r *runner, n *node.Manager, d NodeDeps, port string) {
	browse, announce := lanModes(d.Demo, d.DeviceAddr, d.LANAnnounce)
	if !browse || n.CA == nil {
		return
	}
	p, err := strconv.Atoi(port)
	if err != nil {
		return
	}
	listen := d.LANTransport
	if listen == nil {
		listen = func() (mdns.Transport, error) { return mdns.ListenUDP(log.Printf) }
	}
	cfg := mdns.Config{Self: mdns.Instance{Name: n.Name, CA: n.CA.Fingerprint(), Port: p}, Announce: announce,
		Active: n.InWorkspace, // only while in a workspace or with an invite out
		Allow:  lanAllow(d.DeviceAddr), Found: func(in mdns.Instance) {
			addrs := make([]string, 0, len(in.Addrs))
			for _, a := range in.Addrs {
				addrs = append(addrs, netip.AddrPortFrom(a, uint16(in.Port)).String())
			}
			source := ""
			if in.From.IsValid() {
				source = in.From.WithZone("").String()
			}
			n.LANFound(in.Name, in.CA, addrs, source, in.TTL == 0)
		}}
	if announce {
		log.Printf("lan discovery: on; %s is announced on the LAN (%s) while it is in a workspace or has an invite out; \"lanAnnounce\": false in config.json turns that off", n.Name, mdns.ServiceType)
	} else {
		log.Printf("lan discovery: looking for this workspace's machines on the LAN, not announcing this one (lanAnnounce is off)")
	}
	r.run("lan discovery", func(ctx context.Context) {
		// Here, not at wiring: a deck that fails to start opens no socket.
		// One that can't be opened now (the network isn't up yet, after a
		// wake) is tried again, with backoff, rather than left off until
		// the next restart.
		wait := lanRetryMin
		for {
			t, err := listen()
			if err == nil {
				if wait > lanRetryMin {
					log.Printf("lan discovery: on again")
				}
				mdns.Run(ctx, t, cfg)
				return
			}
			if wait == lanRetryMin {
				log.Printf("lan discovery: off for now, tried again from time to time: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			wait = min(2*wait, lanRetryMax)
		}
	})
}
