package node

// Held machines: when a machine is removed, the machines it introduced here
// are cut off until an admin here says they stay.
//
// An introduction is one machine's word for another: any admin member may
// introduce a machine, and the machine it introduces joins every member
// with admin scope (introduce.go). So a machine you remove could, before
// you removed it, have introduced a second identity of its own, and keep
// its way in through it. Removal can't tell such a machine from a real one
// the removed machine happened to bring in, so it doesn't remove anything
// more; it holds them instead:
//
//   - When this machine forgets a removed machine X (Remove, or a removal
//     it took from another member: applyRemovals), every machine linked
//     here whose IntroducedBy is X is held: its device here is revoked (its
//     certificate stops working at once) and narrowed to view (so no check
//     that reads its scope, such as whose removals and records are taken,
//     counts it as an admin), its entry stays in machines.json with Held
//     set, and this machine stops calling it (Client).
//   - A machine that joined here with a code (IntroducedBy empty) is never
//     held: a person here made that code.
//   - `agentctl machines confirm <name>` (Confirm) lets it back with the
//     scope it had, and clears IntroducedBy: from then on it is there on
//     this machine's word. `agentctl machines remove <name>` takes it out.
//     A join with a code made here does the same as a confirm; a join with
//     an introduction token is refused while it is held.
//   - Each member applies this to its own machines.json: the removal is the
//     record every member takes already, so nothing new travels.
//
// Nothing goes on its own: agentctl machines, agentctl doctor (a workspace
// warning), the Machines page and the removal's answer name each held
// machine and who brought it in.

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// Held says why a machine is cut off here (Machine.Held).
type Held struct {
	// Because is the removed machine that introduced it here.
	Because string    `json:"because"`
	Since   time.Time `json:"since"`
	// Scope is what it could do here before: Confirm gives it back.
	Scope access.Scope `json:"scope"`
}

// errHeld is a call to a machine this one holds (Client).
var errHeld = errors.New("held: the machine that introduced it was removed")

// holdIntroducedBy holds every machine linked here that removed introduced.
// It is safe to call again: a held machine stays as it is. names: the
// machines it held now.
func (m *Manager) holdIntroducedBy(removed string) (names []string) {
	for _, x := range m.List() {
		if x.IntroducedBy != removed || x.Held != nil || x.Name == removed {
			continue
		}
		h := &Held{Because: removed, Since: m.clock().UTC(), Scope: devices.NodeJoinScope}
		if d, ok := m.Devices.Get(x.Name); ok && d.Kind == devices.Node {
			if !d.Revoked {
				h.Scope = d.Scope
			} else if d.Scope != "" {
				h.Scope = d.Scope // revoked by hand before: keep what it had
			}
		}
		if _, ok, err := m.edit(x.Name, func(y *Machine) bool {
			if y.Held != nil || y.IntroducedBy != removed {
				return false
			}
			y.Held = h
			return true
		}); err != nil || !ok {
			if err != nil {
				log.Printf("node: %s not held, tried again soon: %v", x.Name, briefErr(err))
			}
			continue
		}
		// The entry says held first: a stop here holds it at the next turn
		// (the device is cut off below either way, and again then).
		_ = m.Devices.SetScope(x.Name, access.View)
		_ = m.Devices.Revoke(x.Name)
		m.dropClient(x.Name)
		m.audit(x.Name, "hold", http.StatusOK, "cut off here: introduced by "+removed+", which was removed; agentctl machines confirm "+x.Name+" lets it back")
		log.Printf("node: %s is held: %s introduced it and was removed; agentctl machines confirm %s lets it back, agentctl machines remove %s takes it out", x.Name, removed, x.Name, x.Name)
		names = append(names, x.Name)
	}
	sort.Strings(names)
	return names
}

// heldAgain cuts a held machine's device off again, for a hold a stop
// interrupted (applyRemovals, every turn).
func (m *Manager) heldAgain() {
	for _, x := range m.List() {
		if x.Held == nil {
			continue
		}
		if d, ok := m.Devices.Get(x.Name); ok && d.Kind == devices.Node && (!d.Revoked || d.Scope != access.View) {
			_ = m.Devices.SetScope(x.Name, access.View)
			_ = m.Devices.Revoke(x.Name)
		}
	}
}

// HeldMachines is every machine held here, by name.
func (m *Manager) HeldMachines() map[string]Held {
	out := map[string]Held{}
	for _, x := range m.List() {
		if x.Held != nil {
			out[x.Name] = *x.Held
		}
	}
	return out
}

// Confirm lets a held machine back: its device gets the scope it had, its
// certificate works again, and it is linked here on this machine's word
// from now on (IntroducedBy is cleared).
func (m *Manager) Confirm(name string) error {
	x, ok := m.Get(name)
	if !ok {
		return errorf("no machine called %q: agentctl machines lists them", name)
	}
	if x.Held == nil {
		return errorf("%s isn't held: nothing to confirm", name)
	}
	if err := m.release(name, x.Held.Scope); err != nil {
		return err
	}
	m.audit(name, "confirm", http.StatusOK, fmt.Sprintf("let back by an admin here (it was held: introduced by %s, which was removed), scope %s", x.Held.Because, x.Held.Scope))
	log.Printf("node: %s is confirmed here: linked again, scope %s", name, x.Held.Scope)
	m.wakeAll()
	return nil
}

// release ends name's hold: the device gets scope and works again, and
// the entry no longer names who introduced it.
func (m *Manager) release(name string, scope access.Scope) error {
	if scope == "" {
		scope = devices.NodeJoinScope
	}
	if err := m.Devices.SetScope(name, scope); err != nil && !errors.Is(err, devices.ErrUnknown) {
		return err
	}
	if err := m.Devices.Reinstate(name); err != nil && !errors.Is(err, devices.ErrUnknown) {
		return err
	}
	_, _, err := m.edit(name, func(y *Machine) bool {
		y.Held, y.IntroducedBy = nil, ""
		return true
	})
	return err
}

// releaseForCode ends name's hold for a join with a code made here: the
// person who made the code says it stays. A machine that isn't held is
// left as it is.
func (m *Manager) releaseForCode(name string) {
	if x, ok := m.Get(name); ok && x.Held != nil {
		if err := m.release(name, x.Held.Scope); err != nil {
			log.Printf("node: %s's hold not ended for its join: %v", name, briefErr(err))
			return
		}
		m.audit(name, "confirm", http.StatusOK, "joined again with a code made here: no longer held")
	}
}

// isHeld says whether name is held here.
func (m *Manager) isHeld(name string) bool {
	x, ok := m.Get(name)
	return ok && x.Held != nil
}
