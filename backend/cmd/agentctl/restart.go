package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/admin"
	"github.com/brushknight/agents-deck/backend/internal/daemon"
	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/server"
)

// wireRestart gives the management API the deck's restarts (the daemon's,
// or the demo's simulated ones) and puts each outcome in the audit log.
func wireRestart(adm *admin.Admin, ctl server.Controller, srv *server.Server) {
	r, ok := ctl.(admin.Restarter)
	if !ok {
		return
	}
	adm.Restarter = r
	if d, ok := ctl.(*daemon.Daemon); ok {
		d.Audit = func(res model.RestartResult) {
			code := http.StatusOK
			switch res.Result {
			case model.RestartFailed:
				code = http.StatusUnprocessableEntity
			case model.RestartSkipped:
				code = http.StatusConflict
			}
			detail := res.Result
			if res.Reason != "" {
				detail += ": " + res.Reason
			}
			srv.Audit.Log(devices.AuditEntry{Device: "restart", Action: "restart " + res.ID, Status: code, Detail: detail})
		}
	}
}

// restartWait is how long agentctl restart waits for each agent to be back.
const restartWait = 90 * time.Second

// restartCmd: agentctl restart <agent>... [--force] [--dry-run], or
// agentctl restart --all-idle [--dry-run]. It waits until each agent is back
// on its conversation and prints one line per agent.
func restartCmd(args []string) error {
	fs := flag.NewFlagSet("restart", flag.ExitOnError)
	force := fs.Bool("force", false, "also restart an agent that is working or waiting on a question")
	dry := fs.Bool("dry-run", false, "only say what would happen")
	allIdle := fs.Bool("all-idle", false, "restart every idle Claude agent, one at a time")
	idleOnly := fs.Bool("idle-only", false, "with agents named: skip the ones that aren't idle (the default; --force overrides)")
	_ = fs.Parse(reorder(args, nil))
	refs := fs.Args()
	_ = idleOnly // idle only is the default; the flag says so out loud
	switch {
	case *allIdle && len(refs) > 0:
		return errors.New("usage: agentctl restart <agent>... [--force] [--dry-run], or agentctl restart --all-idle [--dry-run]")
	case *allIdle && *force:
		return errors.New("--all-idle restarts idle agents only; name an agent to --force it")
	case !*allIdle && len(refs) == 0:
		return errors.New("usage: agentctl restart <agent>... [--force] [--dry-run], or agentctl restart --all-idle [--dry-run]")
	}
	var results []model.RestartResult
	if *allIdle {
		var res struct{ Results []model.RestartResult }
		if err := call("POST", "/admin/v1/agents/restart-idle", map[string]bool{"dry": *dry}, &res); err != nil {
			return err
		}
		results = res.Results
	} else {
		for _, ref := range refs {
			a, err := resolve(ref, "restart")
			if err != nil {
				return err
			}
			var res model.RestartResult
			if err := callAny("POST", "/admin/v1/agents/"+url.PathEscape(a.ID)+"/restart", map[string]bool{"force": *force, "dry": *dry}, &res); err != nil {
				return err
			}
			results = append(results, res)
		}
	}
	failed := false
	for _, res := range results {
		if res.Result == model.RestartStarted {
			res = waitRestart(res)
		}
		fmt.Println(restartLine(res))
		failed = failed || res.Result == model.RestartFailed
	}
	if failed {
		return errors.New("some agents didn't restart (see above); a failed one stays ended on its conversation: agentctl resume <agent> tries again")
	}
	return nil
}

// waitRestart polls an agent's restart until it is done.
func waitRestart(res model.RestartResult) model.RestartResult {
	for end := time.Now().Add(restartWait); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
		var st model.RestartResult
		if call("GET", "/admin/v1/agents/"+url.PathEscape(res.ID)+"/restart", nil, &st) != nil {
			continue
		}
		if st.Result != model.RestartStarted && st.Result != "" {
			if st.Title == "" {
				st.Title = res.Title
			}
			return st
		}
	}
	res.Result, res.Reason = model.RestartFailed, "no answer within "+restartWait.String()+" (agentctl ls shows where it is)"
	return res
}

func restartLine(res model.RestartResult) string {
	name := res.ID
	if res.Title != "" {
		name = res.ID + " " + res.Title
	}
	if res.Reason != "" {
		return fmt.Sprintf("%-28s %s: %s", name, res.Result, res.Reason)
	}
	return fmt.Sprintf("%-28s %s", name, res.Result)
}

// callAny is call for answers whose body matters whatever the status (a
// skipped or failed restart is 409 or 422 with its result).
func callAny(method, path string, in, out any) error {
	b, _ := json.Marshal(in)
	req, _ := http.NewRequest(method, "http://agentd"+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := unixClient(10 * time.Second).Do(req)
	if err != nil {
		return callErr(err, 10*time.Second)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotImplemented {
		var e struct{ Error string }
		_ = json.NewDecoder(resp.Body).Decode(&e)
		return errors.New(e.Error)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
