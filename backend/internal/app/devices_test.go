package app

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/app/listeners"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
)

// Without a device address (a closed deck's config, or deviceAddr "") the
// app builds no device listener: no certificate authority, no TLS config,
// no node (other machines). With one, NewDevicesModule would make a
// certificate authority, whose key goes to the Keychain, so the test has
// none.
func TestNoDeviceAddrNoDeviceListener(t *testing.T) {
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	srv := &server.Server{Store: store.New(nil, "made-up", "0")}
	var r runner
	r.begin()
	defer r.cancel()
	m, err := NewDevicesModule(&r, DevicesDeps{Server: srv, Handlers: &listeners.Handlers{Server: srv}, Host: "made-up.local",
		LANIPs: func() []string { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	if m.TLS != nil || srv.CA != nil || srv.Node != nil || len(r.jobs) != 0 {
		t.Errorf("a deck without a device address set up the device listener: tls %v, ca %v, node %v, jobs %d", m.TLS != nil, srv.CA != nil, srv.Node != nil, len(r.jobs))
	}
}
