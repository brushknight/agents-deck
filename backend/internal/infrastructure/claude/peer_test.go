package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Hand-written lines in the shape Claude Code 2.1 writes; the names, ids and
// socket folder are made up.
const (
	peerMsgID = "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d"
	peerUser  = `{"type":"user","timestamp":"2026-03-04T10:00:00.000Z","isMeta":true,"origin":{"kind":"peer","from":"uds:/tmp/sockets/4242.sock","verifiedPeerPid":4242,"msg_id":"` + peerMsgID + `","name":"Garden Lead","body":"BODY"},"message":{"role":"user","content":"<cross-session-message from=\"uds:/tmp/sockets/4242.sock\" from-name=\"Garden Lead\">BODY</cross-session-message>"}}`
	peerAtt   = `{"type":"attachment","timestamp":"2026-03-04T10:05:00.000Z","attachment":{"type":"queued_command","prompt":"BODY","origin":{"kind":"peer","from":"uds:/tmp/sockets/4243.sock","msg_id":"1a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d","name":"","body":"BODY"}}}`
)

func parse(t *testing.T, s string) line {
	t.Helper()
	var l line
	if err := json.Unmarshal([]byte(s), &l); err != nil {
		t.Fatalf("%v: %s", err, s)
	}
	return l
}

func TestPeerLines(t *testing.T) {
	p, ok := parse(t, peerUser).peer()
	if !ok || p.ID != peerMsgID || p.PID != 4242 || p.Name != "Garden Lead" || p.At.Format("15:04") != "10:00" {
		t.Errorf("user turn: %+v %v", p, ok)
	}
	if p, ok := parse(t, peerAtt).peer(); !ok || p.PID != 4243 || p.Name != "" {
		t.Errorf("during a turn: %+v %v", p, ok)
	}
	// Strict: anything off and it is no message.
	for name, s := range map[string]string{
		"not a peer":       strings.Replace(peerUser, `"kind":"peer"`, `"kind":"user"`, 1),
		"tcp":              strings.Replace(peerUser, `uds:/tmp/sockets/4242.sock`, `tcp:192.0.2.7:4242`, 1),
		"no number":        strings.Replace(peerUser, `/4242.sock`, `/lead.sock`, 1),
		"relative":         strings.Replace(peerUser, `uds:/tmp/sockets/4242.sock`, `uds:4242.sock`, 1),
		"pid 0":            strings.Replace(strings.Replace(peerUser, `/4242.sock`, `/0.sock`, 1), `"verifiedPeerPid":4242`, `"verifiedPeerPid":0`, 1),
		"other pid":        strings.Replace(peerUser, `"verifiedPeerPid":4242`, `"verifiedPeerPid":4343`, 1),
		"bad id":           strings.Replace(peerUser, peerMsgID, "m1", 1),
		"no time":          strings.Replace(peerUser, `"timestamp":"2026-03-04T10:00:00.000Z",`, ``, 1),
		"subagent":         strings.Replace(peerUser, `"isMeta":true`, `"isSidechain":true`, 1),
		"other attachment": strings.Replace(peerAtt, `"queued_command"`, `"edited_text_file"`, 1),
		"origin a string":  `{"type":"user","timestamp":"2026-03-04T10:00:00Z","origin":"peer"}`,
		"assistant":        strings.Replace(peerUser, `"type":"user"`, `"type":"assistant"`, 1),
	} {
		if p, ok := parse(t, s).peer(); ok {
			t.Errorf("%s: %+v", name, p)
		}
	}
}

// Tail hands each message to PeerMessage, and an origin it can't read
// costs nothing else on the line.
func TestTailPeers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	usage := `{"type":"assistant","timestamp":"2026-03-04T10:06:00Z","origin":"odd","message":{"id":"msg1","model":"claude-haiku-4-5","usage":{"input_tokens":5,"output_tokens":7}}}`
	_ = os.WriteFile(path, []byte(peerUser+"\n"+peerAtt+"\n"+usage+"\n"), 0o600)
	var got []Peer
	PeerMessage = func(e *sessions.Entry, p Peer) { got = append(got, p) }
	defer func() { PeerMessage = nil }()
	e := &sessions.Entry{Transcript: path, A: model.Agent{ID: "k3f9a2", Tool: "claude", Status: model.Idle}}
	tailOf(e)
	if len(got) != 2 || got[0].PID != 4242 || got[1].PID != 4243 {
		t.Errorf("peers: %+v", got)
	}
	if e.A.Tokens.Output != 7 {
		t.Errorf("usage lost: %+v", e.A.Tokens)
	}
}
