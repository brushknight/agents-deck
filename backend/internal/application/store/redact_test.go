package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// secret is a made-up key with a known shape, built at run time so no
// key-shaped string sits in the source.
var secret = "gh" + "p_" + strings.Repeat("Ab3Xy9Qz", 5)

const mark = "[redacted:github]"

func TestStoreRedactsAgentText(t *testing.T) {
	s := New(nil, "test", "0")
	s.Add(&sessions.Entry{A: model.Agent{ID: "a1", Title: "a1", LastPrompt: "deploy with " + secret}})
	s.Update("a1", func(e *sessions.Entry) bool {
		e.A.LastAnswer = "used " + secret
		e.A.AITitle = "rotate " + secret
		e.A.Activity = &model.Activity{Tool: "Bash", Detail: "export GH=" + secret}
		e.A.Waiting = &model.Prompt{ID: "p1", Kind: "permission", Title: "run " + secret + "?",
			Detail: "curl -H 'Authorization: token " + secret + "'", Context: secret,
			Options: []model.Option{{Key: "1", Label: "yes, " + secret}}}
		e.A.Subagents = []model.Subagent{{ID: "s1", Title: "check " + secret}}
		e.A.Error = &model.ErrInfo{Message: "API Error: " + secret}
		return true
	})
	s.Each(func(e *sessions.Entry) bool { return false })

	e, _ := s.Get("a1")
	if e.A.Error == nil || e.A.Error.Message != "API Error: "+mark {
		t.Errorf("error: %+v", e.A.Error)
	}
	b, _ := json.Marshal(e.A)
	if strings.Contains(string(b), secret) {
		t.Fatalf("the secret is still in the agent: %s", b)
	}
	snap, _ := json.Marshal(snapshotOf(s))
	if strings.Contains(string(snap), secret) {
		t.Fatalf("the secret is still in the snapshot: %s", snap)
	}
	if e.A.LastPrompt != "deploy with "+mark || e.A.Waiting.Options[0].Key != "1" || e.A.Waiting.Title != "run "+mark+"?" {
		t.Errorf("redacted wrong: %+v / %+v", e.A.LastPrompt, e.A.Waiting)
	}
}

func TestStoreRedactsSavedState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	old := []*sessions.Entry{{A: model.Agent{ID: "a1", Title: "a1", LastPrompt: "token " + secret}}}
	b, _ := json.Marshal(old)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(fileAt(path), "test", "0")
	s.Load()
	if e, _ := s.Get("a1"); e.A.LastPrompt != "token "+mark {
		t.Errorf("state saved before redaction kept the secret: %q", e.A.LastPrompt)
	}
}

func TestStoreKeepsOrdinaryText(t *testing.T) {
	s := New(nil, "test", "0")
	s.Add(&sessions.Entry{A: model.Agent{ID: "a1", Title: "a1", LastPrompt: "fix the failing test in queue_test.go"}})
	if e, _ := s.Get("a1"); e.A.LastPrompt != "fix the failing test in queue_test.go" {
		t.Errorf("ordinary prompt changed: %q", e.A.LastPrompt)
	}
}

// The store redacts an activity or an error into a new value. The one it
// was given stays as it was: a watcher that built it may still read it, and
// so may a snapshot taken a moment before. Run with -race.
func TestStoreRedactsIntoNewValues(t *testing.T) {
	s := New(nil, "test", "0")
	s.Add(&sessions.Entry{A: model.Agent{ID: "a1", Title: "a1"}})
	act := &model.Activity{Tool: "Bash", Detail: "export GH=" + secret}
	er := &model.ErrInfo{Message: "API Error: " + secret}
	stop := make(chan struct{})
	done := make(chan bool)
	go func() { // a reader holding what it built, and taking copies
		seen := true
		for {
			select {
			case <-stop:
				done <- seen
				return
			default:
			}
			seen = seen && strings.Contains(act.Detail, secret) && strings.Contains(er.Message, secret)
			for _, e := range s.Entries() {
				a := e.A
				if a.Error != nil {
					_ = a.Error.Message
				}
				if a.Activity != nil {
					_ = a.Activity.Detail
				}
			}
		}
	}()
	for i := 0; i < 50; i++ {
		s.Update("a1", func(e *sessions.Entry) bool {
			e.A.Activity, e.A.Error = act, er
			return true
		})
	}
	close(stop)
	if !<-done || !strings.Contains(act.Detail, secret) || !strings.Contains(er.Message, secret) {
		t.Errorf("the store wrote to the values it was given: %q, %q", act.Detail, er.Message)
	}
	e, _ := s.Get("a1")
	if e.A.Activity.Detail != "export GH="+mark || e.A.Error.Message != "API Error: "+mark {
		t.Errorf("stored: %q, %q", e.A.Activity.Detail, e.A.Error.Message)
	}
}
