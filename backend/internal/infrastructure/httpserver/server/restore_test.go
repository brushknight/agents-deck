package server

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/sessionsrestore"
)

type restoringCtl struct {
	fakeCtl
	asked [][]string
}

func (r *restoringCtl) RestoreJSON(ids []string) any {
	r.asked = append(r.asked, ids)
	return []map[string]string{}
}

// POST /v1/restore takes an optional list of agent ids.
func TestRestoreIDs(t *testing.T) {
	s, _ := newTestServer()
	ctl := &restoringCtl{}
	s.Ctl = ctl
	h := s.DeviceHandler()
	boss := map[string]string{"Device": "boss"}
	if w := do(h, "POST", "/v1/restore", "", boss); w.Code != 200 {
		t.Fatalf("restore all: %d %s", w.Code, w.Body)
	}
	w := do(h, "POST", "/v1/restore", `{"ids":["abc123","def456"]}`, boss)
	var res struct{ Results []any }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &res) != nil || res.Results == nil {
		t.Fatalf("restore some: %d %s", w.Code, w.Body)
	}
	if len(ctl.asked) != 2 || len(ctl.asked[0]) != 0 || !slices.Equal(ctl.asked[1], []string{"abc123", "def456"}) {
		t.Fatalf("asked: %q", ctl.asked)
	}
}

// restoreBody is {"ids": ["abc123", "def456", "zz…"]} of n bytes, and its ids.
func restoreBody(n int) (string, []string) {
	long := strings.Repeat("z", n-len(`{"ids":["abc123","def456",""]}`))
	ids := []string{"abc123", "def456", long}
	raw, _ := json.Marshal(map[string][]string{"ids": ids})
	return string(raw), ids
}

// A list at the limit restores exactly its ids; one a byte past it is
// refused with 400 and one audit line, and restores nothing, over HTTP and
// from a board alike. It never reads as no list (every lost agent).
func TestRestoreLimit(t *testing.T) {
	const limit = 16 << 10 // the documented limit, not apperrors.RestoreBodyMax: a test that read it would follow it
	atLimit, ids := restoreBody(limit)
	over, _ := restoreBody(limit + 1)
	if len(atLimit) != limit || len(over) != limit+1 {
		t.Fatalf("bodies of %d and %d bytes", len(atLimit), len(over))
	}
	boss := map[string]string{"Device": "boss"}
	tooLong := `{"error":` + strconv.Quote(apperrors.RestoreBodyHelp) + `}`
	type call func(s *Server, body string) (int, string)
	overHTTP := func(s *Server, body string) (int, string) {
		w := do(s.DeviceHandler(), "POST", "/v1/restore", body, boss)
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	fromBoard := func(s *Server, body string) (int, string) {
		d, _ := s.Devices.Get("boss")
		var in struct {
			IDs []string `json:"ids"`
		}
		_ = json.Unmarshal([]byte(body), &in)
		code, out := s.BoardCall(d, sessionsrestore.SessionsRestoreCommand{IDs: in.IDs, Caller: d.Caller()}, map[string][]string{"ids": in.IDs})
		return code, strings.TrimSpace(string(out))
	}
	for name, send := range map[string]call{"http": overHTTP, "board": fromBoard} {
		s, _ := newTestServer()
		ctl := &restoringCtl{}
		s.Ctl = ctl
		if code, out := send(s, atLimit); code != 200 {
			t.Fatalf("%s: at the limit: %d %s", name, code, out)
		}
		if len(ctl.asked) != 1 || !slices.Equal(ctl.asked[0], ids) {
			t.Fatalf("%s: at the limit asked %d lists, want exactly the 3 ids", name, len(ctl.asked))
		}
		before := len(auditLines(t, s))
		if code, out := send(s, over); code != 400 || out != tooLong {
			t.Fatalf("%s: a byte over: %d %s", name, code, out)
		}
		if len(ctl.asked) != 1 {
			t.Fatalf("%s: a byte over restored %d more lists", name, len(ctl.asked)-1)
		}
		lines := auditLines(t, s)[before:]
		if len(lines) != 1 || lines[0].Action != "POST /v1/restore" || lines[0].Status != 400 {
			t.Fatalf("%s: audit lines for a byte over: %+v", name, lines)
		}
	}
}
