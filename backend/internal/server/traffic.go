package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/traffic"
)

// trafficOf says which kind of traffic a call is and which agent it is aimed
// at, from its method and path alone (never its body): "" for a call that
// isn't traffic (reads, and everything not aimed at one agent).
func trafficOf(method, path string) (kind, to string) {
	if method != http.MethodPost {
		return "", ""
	}
	if rest, ok := strings.CutPrefix(path, "/v1/agents/"); ok {
		parts := strings.Split(rest, "/")
		switch {
		case len(parts) == 2 && parts[1] == "prompt":
			return traffic.KindPrompt, parts[0]
		case len(parts) == 2 && parts[1] == "answer":
			return traffic.KindAnswer, parts[0]
		case len(parts) == 2 && parts[1] == "interrupt":
			return traffic.KindInterrupt, parts[0]
		case len(parts) == 4 && parts[1] == "queue" && parts[3] == "cancel":
			return traffic.KindCancel, parts[0]
		}
		return "", ""
	}
	if rest, ok := strings.CutPrefix(path, "/admin/v1/agents/"); ok {
		if id, ok := strings.CutSuffix(rest, "/restart"); ok && id != "" && !strings.Contains(id, "/") {
			return traffic.KindRestart, id
		}
	}
	return "", ""
}

// senderOf turns who made a call (the caller's name: "web", "local",
// "mcp:<token>[/<agent id>]" or a device's name) into the event's sender and
// transport. ok is false for a call another machine made: it counted it.
func senderOf(who string) (from, via string, ok bool) {
	switch {
	case who == "web":
		return "web", traffic.ViaWeb, true
	case who == "local":
		return "local", traffic.ViaLocal, true
	case strings.HasPrefix(who, "mcp:"):
		if _, agent, ok := strings.Cut(strings.TrimPrefix(who, "mcp:"), "/"); ok && agent != "" {
			return agent, traffic.ViaMCP, true
		}
		return traffic.Unknown, traffic.ViaMCP, true
	case strings.Contains(who, "@"):
		return "", "", false // from another machine's outbox (nodes.go)
	}
	return who, traffic.ViaDevice, true
}

// recordTraffic adds one event, when the service keeps traffic.
func (s *Server) recordTraffic(who, to, kind string) {
	if s.Traffic == nil || to == "" {
		return
	}
	from, via, ok := senderOf(who)
	if !ok {
		return
	}
	machine := ""
	if s.Store != nil && s.Store.Machine != nil {
		machine = s.Store.Machine()
	}
	s.Traffic.Add(traffic.Event{From: from, To: to, Kind: kind, Via: via, Machine: machine})
}

// trafficAfter records the call r made as traffic once it has succeeded. A
// restart counts once it is under way (202), a start from a project once it
// answered with the new agent's id (captured: the body, at most 4 KB).
func (s *Server) trafficAfter(who string, r *http.Request, code int, body []byte) {
	if code < 200 || code >= 300 {
		return
	}
	if kind, to := trafficOf(r.Method, r.URL.Path); kind != "" {
		if kind == traffic.KindRestart && code != http.StatusAccepted {
			return // a dry run
		}
		s.recordTraffic(who, to, kind)
		return
	}
	if isProjectStart(r.Method, r.URL.Path) {
		var started struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(body, &started) == nil {
			s.recordTraffic(who, started.ID, traffic.KindStart)
		}
	}
}

// isProjectStart: POST /admin/v1/projects/{name}/start, which starts an agent.
func isProjectStart(method, path string) bool {
	rest, ok := strings.CutPrefix(path, "/admin/v1/projects/")
	return ok && method == http.MethodPost && strings.HasSuffix(rest, "/start") && strings.Count(rest, "/") == 1
}

// captureWriter keeps the first 4 KB of an answer, for trafficAfter.
type captureWriter struct {
	*statusWriter
	buf bytes.Buffer
}

func (w *captureWriter) Write(b []byte) (int, error) {
	if room := 4096 - w.buf.Len(); room > 0 {
		w.buf.Write(b[:min(len(b), room)])
	}
	return w.statusWriter.Write(b)
}

// trafficPulse is the body of event: traffic on /v1/events.
type trafficPulse struct {
	From string    `json:"from"`
	To   string    `json:"to"`
	Kind string    `json:"kind"`
	At   time.Time `json:"at"`
}
