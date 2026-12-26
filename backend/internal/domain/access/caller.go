package access

import "strings"

// Kind is what sort of caller made a request.
type Kind int

const (
	KindLocal  Kind = iota + 1 // this computer: agentctl, the socket
	KindWeb                    // the dashboard on 127.0.0.1
	KindDevice                 // a paired device or board, by its name
	KindToken                  // an MCP client, by its token's name
)

// Caller is who made a request. Its String is the name the audit log, the
// queue's "by" and traffic show:
//
//	local, web, <device>, mcp:<token>, mcp:<token>/<agent id>,
//	and any of those with @<machine> when another machine forwarded it.
//
// Agent, the agent an MCP call comes from, is a label, never a permission:
// on /local/mcp the agent names itself. A kind read back from a name is a
// label too: new devices and machines can't be named local, web or telegram
// (devices.ValidName), but one saved under such a name before still can be.
// The surface and the scope decide what a call may do.
type Caller struct {
	Kind    Kind
	Name    string // the device's or token's name
	Agent   string // KindToken: the agent the call comes from ("" when the deck can't tell)
	Machine string // the machine that forwarded the call ("" for this one)

	// What the transport checked, for the bus: the scope the caller holds
	// and where the call came in. Neither is part of the name.
	Scope Scope
	Via   Surface
	// FromMachine: another machine of the workspace sent the call, which
	// runs on this machine only and never goes on to a third one.
	FromMachine bool
}

// Token is an MCP client's caller.
func Token(name, agent string) Caller { return Caller{Kind: KindToken, Name: name, Agent: agent} }

// At is the same caller, forwarded by another machine.
func (c Caller) At(machine string) Caller {
	c.Machine = machine
	return c
}

// Holding is the same caller, with the scope it holds, coming in on via.
func (c Caller) Holding(scope Scope, via Surface) Caller {
	c.Scope, c.Via = scope, via
	return c
}

func (c Caller) String() string {
	var s string
	switch c.Kind {
	case KindLocal:
		s = "local"
	case KindWeb:
		s = "web"
	case KindToken:
		s = "mcp:" + c.Name
		if c.Agent != "" {
			s += "/" + c.Agent
		}
	default:
		s = c.Name
	}
	if c.Machine != "" {
		s += "@" + c.Machine
	}
	return s
}

// ParseCaller reads a caller's name back, as String writes it. An MCP
// caller's name ends at the first slash and its agent is the rest, so a
// forwarded MCP call keeps its machine inside Agent, as the name has always
// been read. "" is this computer.
func ParseCaller(s string) Caller {
	if rest, ok := strings.CutPrefix(s, "mcp:"); ok {
		name, agent, _ := strings.Cut(rest, "/")
		return Token(name, agent)
	}
	if i := strings.LastIndex(s, "@"); i >= 0 {
		return ParseCaller(s[:i]).At(s[i+1:])
	}
	switch s {
	case "", "local":
		return Caller{Kind: KindLocal}
	case "web":
		return Caller{Kind: KindWeb}
	}
	return Caller{Kind: KindDevice, Name: s}
}
