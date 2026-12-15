// Package doctorcheck is the query behind agentctl doctor: is this computer
// ready to run agents?
package doctorcheck

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// DoctorCheckQuery asks for the doctor's checks, one line each. It works on
// this computer only: the checks read the machine they run on.
type DoctorCheckQuery struct {
	Caller access.Caller // set by the transport
}

// Name: it has no route. agentctl runs the checks itself, so they work
// while the service is down.
func (DoctorCheckQuery) Name() string            { return "agentctl doctor" }
func (DoctorCheckQuery) Need() access.Scope      { return access.Admin }
func (DoctorCheckQuery) Surface() access.Surface { return access.Local }
func (c DoctorCheckQuery) By() access.Caller     { return c.Caller }
