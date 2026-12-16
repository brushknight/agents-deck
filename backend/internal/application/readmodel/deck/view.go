package deck

import "github.com/brushknight/agents-deck/backend/internal/domain/model"

// Trick is the magic trick as the deck keeps it (docs/features.md): its
// settings, and what the receiver holds.
type Trick interface {
	Trick() TrickState
}

// TrickState is the trick now. Off, it is the zero value.
type TrickState struct {
	On              bool
	Giver, Receiver string // the devices' names
	// The corners each one's tiles fly to and from.
	GiverArrive, GiverLeave, ReceiverArrive, ReceiverLeave string
	// Taken is the agents the receiver holds, while it still says so (it
	// repeats itself every few seconds). None: nothing is taken.
	Taken map[string]bool
}

// View is the state as viewer (a caller's name: access.Caller.String) sees
// it: the giver without the taken agents, and the giver and the receiver
// with their part in the trick. Every other caller sees st as it is.
func (m *Model) View(st model.State, viewer string) model.State {
	if m.Magic == nil {
		return st
	}
	t := m.Magic.Trick()
	if !t.On || viewer != t.Giver && viewer != t.Receiver {
		return st
	}
	taken := len(t.Taken) > 0
	out := st
	if viewer == t.Receiver {
		out.Magic = &model.Magic{Role: "receiver", Taken: taken, Arrive: t.ReceiverArrive, Leave: t.ReceiverLeave}
		return out
	}
	out.Magic = &model.Magic{Role: "giver", Taken: taken, Arrive: t.GiverArrive, Leave: t.GiverLeave}
	if taken {
		out.Agents = make([]model.Agent, 0, len(st.Agents))
		for _, a := range st.Agents {
			if !t.Taken[a.ID] {
				out.Agents = append(out.Agents, a)
			}
		}
	}
	return out
}
