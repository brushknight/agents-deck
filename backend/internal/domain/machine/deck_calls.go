package machine

import (
	"encoding/json"
	"strings"
)

// deckCalls are the API's calls for a whole machine, not one agent, that
// go to another machine (multi-node): starting an agent there, and
// bringing back that machine's own lost agents. Like an agent call, each
// runs there with the scope of who asked, as that machine's own API takes
// it. Nothing else for a whole machine goes between machines.
var deckCalls = map[string]bool{
	"POST /v1/agents":  true, // start an agent
	"POST /v1/restore": true, // bring back lost agents
}

// DeckCall says whether method and path are one of the API's calls for a
// whole machine that may go to another machine, written as the deck
// writes them: the path alone, no query, nothing after it.
func DeckCall(method, path string) bool { return deckCalls[method+" "+path] }

// GoesOn says whether a call for a whole machine names another machine
// than self in its body: a start with "machine" set to another one, or a
// restore of an agent with a machine tag (<id>@<tag>). A machine runs a
// call another machine sent only for itself, so such a call is refused:
// a call never goes on to a third machine. A body this can't read counts
// as going on (another reader might take what this one can't); no body
// doesn't (a restore of this machine's own); a path that isn't a call for
// a whole machine never does.
func GoesOn(path string, body []byte, self string) bool {
	var in struct {
		Machine string   `json:"machine"`
		IDs     []string `json:"ids"`
	}
	if len(body) == 0 {
		return false
	}
	if json.Unmarshal(body, &in) != nil {
		return DeckCall("POST", path)
	}
	switch path {
	case "/v1/agents":
		return in.Machine != "" && !strings.EqualFold(in.Machine, self)
	case "/v1/restore":
		for _, id := range in.IDs {
			if strings.Contains(id, "@") {
				return true
			}
		}
	}
	return false
}

// PinHere is the body a start another machine sent runs with here: the
// same, with "machine" set to self, so it starts here or not at all (a
// project with no folder here is refused, never sent on to the machine
// that has one). Other calls, and a body that isn't a JSON object, are
// left as they are.
func PinHere(path string, body []byte, self string) []byte {
	if path != "/v1/agents" {
		return body
	}
	var in map[string]json.RawMessage
	if json.Unmarshal(body, &in) != nil || in == nil {
		return body
	}
	in["machine"], _ = json.Marshal(self)
	out, err := json.Marshal(in)
	if err != nil {
		return body
	}
	return out
}
