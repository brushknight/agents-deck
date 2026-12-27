package node

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Why a machine didn't answer is said from your side, with what to check;
// the cause stays wrapped.
func TestReachErrWords(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{&net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", Name: "attic.lan", IsNotFound: true}}, "no machine called attic.lan on this network"},
		{&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, "nothing answers at attic.lan:7341: is agents deck running there, and is port 7341 open?"},
		{context.DeadlineExceeded, "attic.lan:7341 doesn't answer: is the machine on and on this network, and is port 7341 open on it?"},
		{&net.OpError{Op: "dial", Err: syscall.EHOSTUNREACH}, "attic.lan:7341 can't be reached from this machine"},
		{&statusError{code: http.StatusNotFound, msg: "404 Not Found"}, "attic.lan:7341 answers, but not as agents deck for joining (404)"},
		{errors.New("something else"), "can't reach attic.lan:7341"},
	}
	for _, c := range cases {
		got := reachErr("attic.lan:7341", c.err)
		if !strings.HasPrefix(got.Error(), c.want) {
			t.Errorf("%v: got %q, want it to start %q", c.err, got, c.want)
		}
		if !errors.Is(got, c.err) {
			t.Errorf("%v: the cause isn't kept", c.err)
		}
	}
}

// A check against an address where nothing listens says so plainly.
func TestCheckNothingListening(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	m := &Manager{Name: "studio"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = m.Check(ctx, addr, "ABCDE-FGHIJ-3D1F9A0C55E2B7A1")
	if err == nil || !strings.HasPrefix(err.Error(), "nothing answers at "+addr) {
		t.Errorf("got %v", err)
	}
	// Something that isn't agents deck (plain HTTP, no TLS) answers.
	ts := httptest.NewServer(http.NotFoundHandler())
	defer ts.Close()
	_, err = m.Check(ctx, strings.TrimPrefix(ts.URL, "http://"), "ABCDE-FGHIJ-3D1F9A0C55E2B7A1")
	if err == nil || !strings.Contains(err.Error(), "but not agents deck") {
		t.Errorf("plain HTTP: got %v", err)
	}
}
