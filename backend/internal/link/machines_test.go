package link

import "testing"

// GET /v1/machines as a board sees it: a machine still connecting reads
// reachable, with connecting set and no round trip; one out of reach keeps
// its away time and one-way flag.
func TestMachineList(t *testing.T) {
	l := machineList([]byte(`{"machines": [
		{"name": "attic", "reachable": true, "connecting": true, "agents": 2},
		{"name": "studio", "reachable": true, "rttMs": 38, "version": "0.7.0", "platform": "Linux", "waiting": 1},
		{"name": "den", "reachable": false, "awaySince": "2026-12-01T10:31:00Z", "oneWay": true}]}`))
	if len(l.Machines) != 3 {
		t.Fatalf("machines: %v", l.Machines)
	}
	if m := l.Machines[0]; !m.Reachable || !m.Connecting || m.RttMs != 0 || m.Agents != 2 {
		t.Errorf("connecting: %v", m)
	}
	if m := l.Machines[1]; !m.Reachable || m.Connecting || m.RttMs != 38 || m.Version != "0.7.0" || m.Platform != "Linux" || m.Waiting != 1 {
		t.Errorf("online: %v", m)
	}
	if m := l.Machines[2]; m.Reachable || m.Connecting || !m.OneWay || m.AwaySinceMs == 0 {
		t.Errorf("out of reach: %v", m)
	}
}
