// Package machine holds the rule for calls between the machines of a
// workspace (multi-node): which calls may go to another machine, and which
// a machine takes from another one. The sending machine and the receiving
// one read a call with the same rule, so a call one of them would refuse
// never runs on the other.
package machine

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// agentCalls are the API's calls for an agent, /v1/agents/{id}/<call>
// (and queue/{qid}/cancel): the only calls that go to another machine.
var agentCalls = map[string]bool{
	"answer": true, "prompt": true, "queue": true, "focus": true, "interrupt": true, "dismiss": true,
	"move": true, "attention": true, "hat": true, "resume": true, "pet/hatch": true, "handoff": true,
	"rank": true, "project": true,
}

// nodeCalls are calls for an agent that go between machines only, never
// through a listener: restarting an agent is on the management API
// (/admin/v1, this computer only), so no board or phone can ask for it,
// but the machine that runs the agent takes it from another machine of
// the workspace, for a caller with admin on both; and handing an agent
// over to the machine that asks for it. Such a call never waits for a
// machine out of reach.
var nodeCalls = map[string]bool{
	"restart":       true,
	"handover/plan": true, "handover/export": true, "handover/read": true, "handover/done": true, // handing an agent over (domain/handover)
}

// NodeCall says whether rest is a call for an agent that only another
// machine sends (nodeCalls).
func NodeCall(rest string) bool { return nodeCalls[rest] }

// Repeatable says whether path (/v1/agents/<id>/<call>) is a call another
// machine sends that changes nothing and gives the same answer when run
// twice: a part of a handover's archive. The receiving machine runs it
// without keeping its key and answer (they would be the archive itself,
// hundreds of parts kept on disk for a week), and at once, beside other
// calls.
func Repeatable(path string) bool {
	_, rest, ok := Received(path)
	return ok && rest == "handover/read"
}

// AgentCall says whether rest is one of the API's calls for an agent,
// written as the deck writes it: no "?", "#", "%", "..", empty part or
// other route.
func AgentCall(rest string) bool {
	if agentCalls[rest] {
		return true
	}
	q, ok := strings.CutPrefix(rest, "queue/")
	qid, cancel := strings.CutSuffix(q, "/cancel")
	return ok && cancel && ValidPart(qid)
}

// Pattern is the route an agent call stands for, as the bus names its
// commands: "queue/{qid}/cancel" for a queue cancel, else the call itself.
func Pattern(rest string) string {
	if strings.HasPrefix(rest, "queue/") && strings.HasSuffix(rest, "/cancel") {
		return "queue/{qid}/cancel"
	}
	return rest
}

// QueueID is the queued prompt a queue cancel names (rest is
// "queue/{qid}/cancel", read with AgentCall); "" for every other call.
func QueueID(rest string) string {
	if Pattern(rest) != "queue/{qid}/cancel" {
		return ""
	}
	return strings.TrimSuffix(strings.TrimPrefix(rest, "queue/"), "/cancel")
}

// partRe is a queue or session id as the deck makes them, one part of a
// path: letters, digits, "-", "_" and ".", never first, so never "." or "..".
var partRe = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]{0,127}$`)

// ValidPart says whether s is a queue or session id as the deck makes them.
func ValidPart(s string) bool { return partRe.MatchString(s) }

// localRe is an agent id as the machine that runs the agent writes it: no
// machine tag, which only other machines add.
var localRe = regexp.MustCompile(`^[a-z0-9]{1,40}$`)

// Received reads a call another machine sent: the path must be
// /v1/agents/<id>/<call> for one of this machine's own agents (no tag) and
// one of the API's calls for an agent (or a NodeCall), with nothing after
// it. It gives the agent's id and the call.
func Received(path string) (id, rest string, ok bool) {
	p, cut := strings.CutPrefix(path, "/v1/agents/")
	if !cut {
		return "", "", false
	}
	id, rest, _ = strings.Cut(p, "/")
	if !localRe.MatchString(id) || !AgentCall(rest) && !NodeCall(rest) {
		return "", "", false
	}
	return id, rest, true
}

// Scope is what a call another machine sent may do here: the scope of the
// caller who asked on that machine, and never more than the machine itself
// holds here. A machine from before 0.8.0 names no scope: its calls hold
// act. A scope that isn't one is refused (ok false).
func Scope(asked string, machine access.Scope) (s access.Scope, ok bool) {
	s = access.Act
	if asked != "" {
		p, err := access.ParseScope(asked)
		if err != nil {
			return "", false
		}
		s = p
	}
	if !machine.Allows(s) {
		s = machine
	}
	return s, true
}

// CleanWords is words from another machine made safe to print or show: no
// control characters (C0, DEL, C1 U+0080 to U+009F, so no escape
// sequence) and no invalid UTF-8; at most max bytes (0: no limit), cut at
// a whole character.
func CleanWords(s string, max int) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r == utf8.RuneError && size <= 1 || r < 0x20 || r == 0x7f || r >= 0x80 && r <= 0x9f {
			continue
		}
		if max > 0 && b.Len()+utf8.RuneLen(r) > max {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}
