// Package link holds the edit rule for the agent map: who may link agents,
// rank them and set their project.
//
// The page, agentctl and devices change anything (their scope is checked
// already). An agent calling over MCP changes the links, rank and project of
// agents ranked below it, and itself: it may lower its own rank, set its own
// project, and link itself with anyone. The rule is advisory: it keeps agents
// from tripping over each other, not a security check; the token's scope is
// the boundary.
package link

import "fmt"

// MayLink says why agent (ranked in ranks) may not link or unlink a and b,
// or nil when it may: it is one end, or both ends rank below it.
func MayLink(agent string, ranks map[string]int, a, b string) error {
	if agent == a || agent == b {
		return nil
	}
	mine := ranks[agent]
	for _, id := range []string{a, b} {
		if ranks[id] >= mine {
			return fmt.Errorf("%s ranks %d, not below %s (%d): an agent changes the links of agents ranked below it, and its own", id, ranks[id], agent, mine)
		}
	}
	return nil
}

// MayRank says why agent may not give id the rank n, or nil when it may: it
// lowers its own, or id ranks below it and stays below it.
func MayRank(agent string, ranks map[string]int, id string, n int) error {
	mine := ranks[agent]
	switch {
	case id == agent && n > mine:
		return fmt.Errorf("an agent may lower its own rank (%d), not raise it", mine)
	case id == agent:
		return nil
	case ranks[id] >= mine:
		return fmt.Errorf("%s ranks %d, not below %s (%d): an agent changes the ranks of agents ranked below it", id, ranks[id], agent, mine)
	case n >= mine:
		return fmt.Errorf("an agent ranks others below itself (%d), not %d", mine, n)
	}
	return nil
}

// MayProject says why agent may not set id's project, or nil when it may:
// it is itself, or id ranks below it.
func MayProject(agent string, ranks map[string]int, id string) error {
	if id == agent || ranks[id] < ranks[agent] {
		return nil
	}
	return fmt.Errorf("%s ranks %d, not below %s (%d): an agent sets the project of agents ranked below it, and its own", id, ranks[id], agent, ranks[agent])
}
