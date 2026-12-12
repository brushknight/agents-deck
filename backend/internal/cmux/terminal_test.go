//go:build !windows

package cmux

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal/terminaltest"
)

// The terminal contract on cmux, answered from its recording. The
// recording is cmux outside Automation mode, which refuses focus; a focus
// that goes through brings the app forward, here through Client.Open.
func TestTerminalContract(t *testing.T) {
	r := terminaltest.Load(t, "cmux")
	f, sock := terminaltest.Serve(t, r, `{"ok":false,"id":"agentsdeck","error":{"code":"unexpected","message":"not in the recording"}}`)
	t.Setenv("CMUX_SOCKET_PATH", sock)
	t.Setenv("HOME", t.TempDir()) // cmux's hooks file is read from here
	hooks := filepath.Join(StateDir(), "claude-hook-sessions.json")
	if err := os.MkdirAll(filepath.Dir(hooks), 0o700); err != nil {
		t.Fatal(err)
	}
	// A session counts while its process lives: the test's own stands in.
	if err := os.WriteFile(hooks, []byte(r.HooksFile(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	var opened []string
	var denied int
	c := Client{Socket: sock, Open: func(app string) error { opened = append(opened, app); return nil }}
	terminaltest.Run(t, terminaltest.Case{
		Term:     Adapter{Client: c, Denied: func(error) { denied++ }},
		Handle:   terminal.Handle{App: "cmux", ID: r.Handle},
		Sent:     f.Sent,
		Want:     r.Want(),
		Screen:   r.Screen,
		FocusErr: func(err error) bool { return errors.Is(err, ErrDenied) },
		Gone: func(t *testing.T) {
			f.Gone(t)
			if err := os.Remove(hooks); err != nil { // cmux drops a session when it ends
				t.Fatal(err)
			}
		},
	})
	if len(opened) != 0 || denied != 1 {
		t.Errorf("a refused focus: opened %q, told of %d refusals", opened, denied)
	}
	for _, x := range r.Exchanges {
		if x.Ask == "focus" && !strings.Contains(strings.ToLower(string(x.Line())), "access denied") {
			t.Errorf("cmux.json: the focus answer must stay cmux's refusal: %s", x.Line())
		}
	}
}

// Once cmux lets the deck in, focus shows the terminal, asks cmux where its
// app is, and brings that app forward.
func TestAdapterFocus(t *testing.T) {
	r := terminaltest.Recording{Exchanges: []terminaltest.Exchange{
		{Ask: "focus", Request: []byte(`{"method":"surface.focus","params":{"surface_id":"S1"}}`), Answer: []byte(`{"ok":true,"id":"agentsdeck","result":{}}`)},
		{Ask: "focus", Request: []byte(`{"method":"system.identify","params":{}}`), Answer: []byte(`{"ok":true,"id":"agentsdeck","result":{"app_bundle_path":"/Applications/Sample.app"}}`)},
	}}
	f, sock := terminaltest.Serve(t, r, `{"ok":false,"error":{"message":"not in the recording"}}`)
	var opened []string
	a := Adapter{Client: Client{Socket: sock, Open: func(app string) error { opened = append(opened, app); return nil }}}
	if err := a.Focus(terminal.Handle{App: "cmux", ID: "S1"}); err != nil {
		t.Fatal(err)
	}
	if got, want := f.Sent(t, ""), r.Want()["focus"]; got != want || len(opened) != 1 || opened[0] != "/Applications/Sample.app" {
		t.Errorf("sent %q, want %q; opened %q", got, want, opened)
	}
}
