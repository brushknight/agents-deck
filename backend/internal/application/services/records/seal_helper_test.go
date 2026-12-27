package records_test

import (
	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
)

// testSealer seals a machine's writes with a seal of the right shape and
// no real signature: these feeds check no seals (no Verifier), and the
// map's ranks only ask whether a write is sealed.
type testSealer string

func (s testSealer) Name() string { return string(s) }

func (s testSealer) Current(seal *replica.Seal) bool { return seal != nil }

func (s testSealer) Seal(e *replica.Entry) {
	seal := &replica.Seal{Key: make([]byte, replica.SealKey), Bind: []byte{1}, Sig: make([]byte, replica.SealSig)}
	if e.Stamp.Node == string(s) && e.Seal == nil {
		e.Seal = seal
	}
	if e.Kind == replica.SetAdd && e.Deleted && e.Removed.Node == string(s) && e.RmSeal == nil {
		e.RmSeal = seal
	}
}

// sealed has f seal what name writes, as a machine in a workspace does.
func sealed(f *feed.Service, name string) *feed.Service {
	if err := f.UseSeals(testSealer(name), nil); err != nil {
		panic(err)
	}
	return f
}
