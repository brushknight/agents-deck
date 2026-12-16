package control

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/clilinkset"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/datafolderopen"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/servicerestart"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/clilink"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/login"
)

// machine records every call; it never touches this computer.
type machine struct {
	log     []string
	noLogin bool
	reg     login.Registration
	setErr  error
	state   clilink.State
	canOpen bool
	openErr error
	demo    bool
}

func (m *machine) Available() bool { return !m.noLogin }
func (m *machine) Registration() login.Registration {
	m.log = append(m.log, "registration")
	return m.reg
}
func (m *machine) Later(on bool) {
	if on {
		m.log = append(m.log, "login on")
	} else {
		m.log = append(m.log, "login off")
	}
}

type cli struct{ m *machine }

func (c cli) State() clilink.State { c.m.log = append(c.m.log, "cli state"); return c.m.state }
func (c cli) Set(on bool) error {
	if on {
		c.m.log = append(c.m.log, "cli on")
	} else {
		c.m.log = append(c.m.log, "cli off")
	}
	return c.m.setErr
}

type folder struct{ m *machine }

func (f folder) CanOpen() bool { return f.m.canOpen }
func (f folder) Open() error   { f.m.log = append(f.m.log, "open"); return f.m.openErr }
func (f folder) Log() string   { return "/made/up/agentd.log" }

func newService(m *machine) *Service {
	return NewService(Deps{Login: m, CLI: cli{m}, Folder: folder{m}, Demo: func() bool { return m.demo }})
}

func refusal(t *testing.T, err error) (int, string) {
	t.Helper()
	var no *apperrors.Refusal
	if !errors.As(err, &no) {
		t.Fatalf("not a refusal: %v", err)
	}
	return no.Status, no.Reason
}

// Only a service registered for this agentctl restarts, and only through
// what starts it at login, after the answer: never in a demo.
func TestRestart(t *testing.T) {
	for _, c := range []struct {
		m    machine
		code int
		msg  string
		log  string
	}{
		{machine{demo: true, reg: login.Registration{Registered: true}}, 409, "demo mode: the service isn't restarted", ""},
		{machine{noLogin: true}, 501, "this platform has no service manager: stop agentctl serve and start it again", ""},
		{machine{}, 409, "the service isn't set to start at login, so it can't restart itself: turn on Start when I log in, or stop agentctl serve and start it again", "registration"},
		{machine{reg: login.Registration{Registered: true, Note: "registered for another agentctl"}}, 409, "the service isn't set to start at login, so it can't restart itself: turn on Start when I log in, or stop agentctl serve and start it again", "registration"},
		{machine{reg: login.Registration{Registered: true, Kind: "launchd"}}, 0, "", "registration login on"},
	} {
		m := c.m
		msg, err := newService(&m).Restart(context.Background(), servicerestart.ServiceRestartCommand{})
		if c.code == 0 {
			if err != nil || msg != "The service restarts now. Agents keep running; boards reconnect in a few seconds." {
				t.Errorf("restart: %q %v", msg, err)
			}
		} else if code, why := refusal(t, err); code != c.code || why != c.msg {
			t.Errorf("%+v: %d %s", c.m, code, why)
		}
		if got := strings.Join(m.log, " "); got != c.log {
			t.Errorf("%+v: calls %q, want %q", c.m, got, c.log)
		}
	}
}

// The agentctl command: a body that doesn't say on or off is 400 before
// anything is looked at; the link's refusals keep their words.
func TestSetCLI(t *testing.T) {
	for _, body := range []string{"", "{", `{}`, `{"installed":"yes"}`, `{"installed":null}`, `[]`,
		`{"installed":true,"x":"` + strings.Repeat("a", 1024) + `"}`} {
		m := &machine{}
		_, err := newService(m).SetCLI(context.Background(), clilinkset.CLILinkSetCommand{Body: strings.NewReader(body)})
		if code, msg := refusal(t, err); code != 400 || msg != `body must be {"installed": true|false}` || len(m.log) != 0 {
			t.Errorf("%.20q: %d %s %v", body, code, msg, m.log)
		}
	}
	for _, c := range []struct {
		err  error
		code int
	}{
		{clilink.ErrNotHere, 501},
		{&clilink.InTheWay{Reason: "/made/up/agentctl points to another agentctl: it stays"}, 409},
		{errors.New("permission denied"), 500},
	} {
		m := &machine{setErr: c.err}
		_, err := newService(m).SetCLI(context.Background(), clilinkset.CLILinkSetCommand{Body: strings.NewReader(`{"installed":false}`)})
		if code, msg := refusal(t, err); code != c.code || msg != c.err.Error() {
			t.Errorf("%v: %d %s", c.err, code, msg)
		}
		if got := strings.Join(m.log, " "); got != "cli off" {
			t.Errorf("%v: calls %q", c.err, got)
		}
	}
	m := &machine{state: clilink.State{Installed: true, Path: "/made/up/agentctl", CanChange: true}}
	st, err := newService(m).SetCLI(context.Background(), clilinkset.CLILinkSetCommand{Body: strings.NewReader(`{"installed":true}`)})
	if err != nil || st != m.state || strings.Join(m.log, " ") != "cli on cli state" {
		t.Errorf("install: %+v %v %v", st, err, m.log)
	}
}

// The data folder: where there is no file manager the answer names the log.
func TestOpenData(t *testing.T) {
	m := &machine{}
	_, err := newService(m).OpenData(context.Background(), datafolderopen.DataFolderOpenCommand{})
	if code, msg := refusal(t, err); code != 501 || msg != "can't open folders here: the log is /made/up/agentd.log" || len(m.log) != 0 {
		t.Errorf("no opener: %d %s %v", code, msg, m.log)
	}
	m = &machine{canOpen: true, openErr: errors.New("no file manager")}
	_, err = newService(m).OpenData(context.Background(), datafolderopen.DataFolderOpenCommand{})
	if code, msg := refusal(t, err); code != 500 || msg != "no file manager" {
		t.Errorf("failed: %d %s", code, msg)
	}
	m = &machine{canOpen: true}
	if _, err := newService(m).OpenData(context.Background(), datafolderopen.DataFolderOpenCommand{}); err != nil || len(m.log) != 1 {
		t.Errorf("open: %v %v", err, m.log)
	}
}
