// Package audit is the port for the audit log: one line per action, under
// who did it. The adapter is devices.Audit (audit.log in the data folder).
package audit

import "github.com/brushknight/agents-deck/backend/internal/application/devices"

// Audit writes one line to the audit log. A nil log writes nothing.
type Audit interface {
	Log(devices.AuditEntry)
}

var _ Audit = (*devices.Audit)(nil)
