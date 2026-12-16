// Package machine holds the rule for calls between the machines of a
// workspace (multi-node): which calls may go to another machine, and which
// a machine takes from another one. The sending machine and the receiving
// one read a call with the same rule, so a call one of them would refuse
// never runs on the other.
package machine

import (
	"regexp"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// agentCalls are the API's calls for an agent, /v1/agents/{id}/<call>
// (and queue/{qid}/cancel): the only calls that go to another machine.
var agentCalls = map[string]bool{
	"answer": true, "prompt": true, "queue": true, "focus": true, "interrupt": true, "dismiss": true,
	"move": true, "attention": true, "hat": true, "resume": true, "pet/hatch": true, "handoff": true,
	"rank": true, "project": true,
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
// one of the API's calls for an agent, with nothing after it. It gives the
// agent's id and the call.
func Received(path string) (id, rest string, ok bool) {
	p, cut := strings.CutPrefix(path, "/v1/agents/")
	if !cut {
		return "", "", false
	}
	id, rest, _ = strings.Cut(p, "/")
	if !localRe.MatchString(id) || !AgentCall(rest) {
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
