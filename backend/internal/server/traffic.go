package server

import (
	"net/http"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/traffic"
)

// trafficTo says which agent a call is aimed at, from its method and path
// alone (never its body): a prompt, an answer, an interrupt, a cancel of a
// queued prompt or a restart. "" for anything else (reads included).
func trafficTo(method, path string) string {
	if method != http.MethodPost {
		return ""
	}
	if rest, ok := strings.CutPrefix(path, "/v1/agents/"); ok {
		parts := strings.Split(rest, "/")
		switch {
		case len(parts) == 2 && (parts[1] == "prompt" || parts[1] == "answer" || parts[1] == "interrupt"):
			return parts[0]
		case len(parts) == 4 && parts[1] == "queue" && parts[3] == "cancel":
			return parts[0]
		}
		return ""
	}
	if rest, ok := strings.CutPrefix(path, "/admin/v1/agents/"); ok {
		if id, ok := strings.CutSuffix(rest, "/restart"); ok && id != "" && !strings.Contains(id, "/") {
			return id
		}
	}
	return ""
}

// senderOf turns who made a call (the caller's name: "web", "local",
// "mcp:<token>[/<agent id>]" or a device's name) into the event's sender. ok
// is false for a call another machine made: that machine counted it.
func senderOf(who string) (from string, ok bool) {
	switch c := access.ParseCaller(who); {
	case c.Kind == access.KindToken:
		if c.Agent != "" {
			return c.Agent, true
		}
		return traffic.Unknown, true
	case c.Machine != "":
		return "", false // from another machine's outbox (nodes.go)
	}
	return who, true
}

// recordTraffic adds one event, when the service keeps traffic.
func (s *Server) recordTraffic(who, to string) {
	if s.Traffic == nil || to == "" {
		return
	}
	if from, ok := senderOf(who); ok {
		s.Traffic.Add(traffic.Event{From: from, To: to})
	}
}

// trafficAfter records the call r made once it has succeeded; a restart
// once it is under way (202, not a dry run).
func (s *Server) trafficAfter(who string, r *http.Request, code int) {
	to := trafficTo(r.Method, r.URL.Path)
	if to == "" || code < 200 || code >= 300 {
		return
	}
	if strings.HasSuffix(r.URL.Path, "/restart") && code != http.StatusAccepted {
		return
	}
	s.recordTraffic(who, to)
}

// trafficPulse is the body of event: traffic on /v1/events.
type trafficPulse struct {
	From string    `json:"from"`
	To   string    `json:"to"`
	At   time.Time `json:"at"`
}
