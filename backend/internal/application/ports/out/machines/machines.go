// Package machines is the port for the other machines of the workspace
// (multi-node): their state, which machine an agent of theirs lives on, and
// sending one of the API's calls for that agent there. The adapter is
// node.Manager; its link keeps the machines connected and its outbox keeps a
// call for a machine out of reach until it is back.
//
// Call and Answer are also what goes between the machines and what the
// outbox keeps on disk, so their JSON stays as it is.
package machines

import (
	"context"
	"encoding/json"
	"time"
)

// State is what this machine knows about another one right now
// (GET /v1/machines, Deck Link MachineList, `agentctl machines`).
type State struct {
	Name      string    `json:"name"`
	Reachable bool      `json:"reachable"`
	AwaySince time.Time `json:"awaySince,omitzero"` // since when it can't be reached
	RTTMs     int       `json:"rttMs,omitempty"`    // the last heartbeat's round trip
	Version   string    `json:"version,omitempty"`
	Waiting   int       `json:"waiting"` // calls in this machine's outbox for it
	// OneWay: it calls this machine, but this machine can't reach it (its
	// port 7341 closed, or no route): its calls arrive, ours wait.
	OneWay bool `json:"oneWay,omitempty"`
}

// Call is one call for another machine: one of the API's calls for one of
// its agents, as that machine's own API takes it.
type Call struct {
	Key string `json:"key"` // unique: the receiver runs it once
	Seq int64  `json:"seq"`
	By  string `json:"by"` // who asked: "local", a device's name, "mcp:<token>", with "@<machine>"
	// Scope is what the caller who asked holds on the machine it asked: the
	// receiver checks the call against it, never against its own trust in
	// the machine. "" (a machine from before 0.8.0): act.
	Scope  string          `json:"scope,omitempty"`
	At     time.Time       `json:"at"`
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body,omitempty"`
}

// Answer is what the other machine said to a call: its API's status and
// body.
type Answer struct {
	Key  string          `json:"key"`
	Code int             `json:"code"`
	Body json.RawMessage `json:"body,omitempty"`
	At   time.Time       `json:"at"`
}

// Machines is the workspace as this machine sees it.
type Machines interface {
	// Self is this machine's name.
	Self() string
	// States is every other machine's state, by name.
	States() []State
	// RemoteOwner is the machine an <id>@<tag> agent lives on, and its id
	// there.
	RemoteOwner(id string) (machine, localID string, ok bool)
	// Forward sends c to machine: now when it can be reached (its answer),
	// else into its outbox (the call waiting, and its place in line). A read
	// never waits: it fails instead.
	Forward(ctx context.Context, machine string, c Call) (a Answer, waiting *Call, position int, err error)
	// Act sends c to machine now and gives its answer, or fails: it never
	// waits in the outbox. A start or a restore goes this way (the away
	// rule: never run a day later), and so does any call that must not
	// wait.
	Act(ctx context.Context, machine string, c Call) (Answer, error)
	// Tag is the tag machine's agents have here (their ids are
	// <id>@<tag>); "" for a machine this one doesn't know.
	Tag(machine string) string
	// SelfTags are the tags the other machines give this one's agents.
	SelfTags() []string
}
