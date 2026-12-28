// Package node joins machines into one workspace (multi-node): each machine
// is a full deck, and the machines that joined trust each other.
//
// Joining works like pairing a phone, both ways. `agentctl machines invite`
// on a member prints a one-time code that carries the start of the member's
// CA fingerprint. `agentctl machines join <address> <code>` on the new
// machine fetches the member's CA over TLS, checks it against the code, and
// then each machine's CA signs a node certificate for the other: each one is
// a device of kind node in the other's devices.json, with the scope of
// devices.NodeJoinScope. Afterwards each machine keeps, in machines.json,
// how to reach the other (address, CA, the client certificate it holds
// there), and the link keeps them connected (link.go). The machine joined
// then introduces the new one to every other member, which it joins with a
// one-time token (introduce.go); every machine keeps the signed member list
// (members.go).
package node

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// JoinCodeTTL is how long a join code works. One use.
const JoinCodeTTL = 5 * time.Minute

// Machine is another machine of the workspace, as this one knows it
// (machines.json, 0600: it holds this machine's key for that machine).
type Machine struct {
	Name          string    `json:"name"`
	Address       string    `json:"address"`       // host:port of its device listener: where it answered last
	CAFingerprint string    `json:"caFingerprint"` // its CA, pinned
	CA            string    `json:"ca"`            // its CA certificate (PEM): verifies its listener
	Cert          string    `json:"cert"`          // this machine's client certificate there (PEM, signed by its CA)
	Key           string    `json:"key"`           // and its key (PEM)
	Joined        time.Time `json:"joined"`
	// Where else it may be (addresses.go): where it answered before, the
	// latest first, and where it says it listens.
	Known     []string `json:"known,omitempty"`
	Announced []string `json:"announced,omitempty"`
	// IntroducedBy is the member that introduced it, when it was linked
	// with an introduction token (introduce.go): that member's records
	// about it are taken (members.go).
	IntroducedBy string `json:"introducedBy,omitempty"`
	// Origin is the member that first brought it into the workspace, when
	// IntroducedBy only passed that on (introduce.go, step 5): it is held
	// when either of them is removed (held.go). Empty: IntroducedBy took
	// it in itself (a code, or a confirm there).
	Origin string `json:"origin,omitempty"`
	// Held: the machine that introduced it was removed, so it is cut off
	// here until an admin here confirms it (held.go). nil: it isn't.
	Held *Held `json:"held,omitempty"`
}

// Manager is this machine's side of the workspace.
type Manager struct {
	Name       string // this machine's name (MachineName)
	Version    string
	CA         *pki.CA
	Devices    *devices.Registry
	Audit      *devices.Audit
	Path       string // machines.json
	DevicePort string // the port other machines reach this one on, e.g. "7341"
	// Announce is where other machines can reach this one, said in every
	// hello (addresses.go); nil: nowhere but the address they have.
	Announce func() []string

	linkState      // link.go
	outboxes       // outbox.go
	indexState     // index.go
	workspaceState // members.go, introduce.go
	feedState      // feed.go
	lanState       // lan.go
	attachState    // attach.go
	viewState      // view.go
	viewerState    // viewer.go
	joinGuard      // joinguard.go

	mu      sync.Mutex
	codes   map[string]time.Time  // join code secret → expiry
	pending map[string]pendingKey // a joining machine's name → the key this machine sent it a request for
	last    map[string]Machine    // machines.json as last read or written (load)
	// lastAt is machines.json's time and size when last read or written
	// (lastKnown): load reads it again only when either changed.
	lastAt    time.Time
	lastSize  int64
	lastKnown bool
	now       func() time.Time
	// migratedOnLoad: a load found an entry from before known addresses
	// (migrated) and the file wasn't saved since; migrateFile saves it.
	migratedOnLoad bool
}

type pendingKey struct {
	keyPEM  []byte
	expires time.Time
	by      string // the join used an introduction token from this machine ("": a code)
}

// SetClock makes the manager see another time (tests: an expired code);
// nil is the real clock.
func (m *Manager) SetClock(now func() time.Time) { m.now = now }

func (m *Manager) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

// MachineName turns a host name into a machine name: lowercase letters,
// digits and dashes, at most 32 (devices.ValidName), without ".local".
func MachineName(host string) string {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSuffix(host, "."), ".local"))
	if i := strings.IndexByte(h, '.'); i > 0 {
		h = h[:i]
	}
	h = strings.Trim(nonName.ReplaceAllString(h, "-"), "-")
	if len(h) > 32 {
		h = strings.TrimRight(h[:32], "-")
	}
	if h == "" {
		return "machine"
	}
	return h
}

var nonName = regexp.MustCompile(`[^a-z0-9-]+`)

// ---- join codes --------------------------------------------------------------------------------

// codeFP is how much of the CA fingerprint a code carries: 16 hex digits.
const codeFP = 16

// Invite makes a one-time join code: a random secret and the start of this
// machine's CA fingerprint, "ABCDE-FGHIJ-3D1F9A0C55E2B7A1".
func (m *Manager) Invite() (string, time.Time, error) {
	if devices.Reserved(m.Name) {
		return "", time.Time{}, fmt.Errorf("this machine is called %q, a name kept for the deck itself: set another machineName in config.json (its projects' folders, links and map tiles move to the new name) and restart before inviting", m.Name)
	}
	b := make([]byte, 7)
	if _, err := rand.Read(b); err != nil {
		return "", time.Time{}, err
	}
	s := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)[:10]
	secret := s[:5] + "-" + s[5:]
	exp := m.clock().Add(JoinCodeTTL)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.codes == nil {
		m.codes = map[string]time.Time{}
	}
	clear(m.codes) // a new code cancels the ones made before it
	m.codes[secret] = exp
	return secret + "-" + caShort(m.CA.Cert.Raw), exp, nil
}

// redeem spends a code's secret: true once, while it's valid.
func (m *Manager) redeem(secret string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for c, exp := range m.codes {
		if subtle.ConstantTimeCompare([]byte(c), []byte(strings.ToUpper(secret))) == 1 {
			delete(m.codes, c)
			return !m.clock().After(exp)
		}
	}
	return false
}

// caShort is the part of a CA's SHA-256 a code carries, upper-case hex.
func caShort(der []byte) string {
	sum := sha256.Sum256(der)
	return strings.ToUpper(hex.EncodeToString(sum[:]))[:codeFP]
}

// parseCode splits "ABCDE-FGHIJ-3D1F9A0C55E2B7A1" into its secret and the
// CA fingerprint part.
func parseCode(code string) (secret, fp string, err error) {
	c := strings.ToUpper(strings.TrimSpace(code))
	i := strings.LastIndexByte(c, '-')
	if i < 0 || len(c)-i-1 != codeFP {
		return "", "", errors.New("that isn't a join code: run `agentctl machines invite` on a machine of the workspace")
	}
	return c[:i], c[i+1:], nil
}

// ---- machines.json -----------------------------------------------------------------------------

// List is every machine this one has joined with, by name.
func (m *Manager) List() []Machine {
	m.mu.Lock()
	defer m.mu.Unlock()
	ms, _ := m.load() // can't be read now: the last good copy
	out := make([]Machine, 0, len(ms))
	for _, x := range ms {
		out = append(out, x)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Get is one machine.
func (m *Manager) Get(name string) (Machine, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ms, _ := m.load()
	x, ok := ms[name]
	return x, ok
}

// load reads machines.json. A file that doesn't parse is set aside
// (filestore.ReadJSONKeep) and the workspace starts without it, so the next
// save can't overwrite the keys it held. A file that can't be read now (too
// many open files, say) stays as it is: load gives the copy it last read or
// wrote and the error, and nothing saves over the file (put, drop and
// SetAddress fail). m.mu held.
//
// It is read again only when its time or size changed since this machine
// last read or wrote it (List and Get are called often: every second by
// Run, on every feed batch): otherwise the copy kept is the answer.
func (m *Manager) load() (map[string]Machine, error) {
	if m.lastKnown {
		if st, err := os.Stat(m.Path); err == nil && st.ModTime().Equal(m.lastAt) && st.Size() == m.lastSize {
			return copyMachines(m.last), nil
		}
	}
	ms := map[string]Machine{}
	if o, err := filestore.Load(m.Path, &ms); o == filestore.NotNow {
		return copyMachines(m.last), err
	}
	m.noteFile()
	if ms == nil {
		ms = map[string]Machine{} // a file holding null
	}
	for name, x := range ms {
		if y, changed := migrated(x); changed {
			ms[name], m.migratedOnLoad = y, true
		}
	}
	m.last = copyMachines(ms)
	return ms, nil
}

// noteFile keeps machines.json's time and size, as just read or written.
// m.mu held.
func (m *Manager) noteFile() {
	st, err := os.Stat(m.Path)
	m.lastKnown = err == nil
	if err == nil {
		m.lastAt, m.lastSize = st.ModTime(), st.Size()
	}
}

func copyMachines(ms map[string]Machine) map[string]Machine {
	out := make(map[string]Machine, len(ms))
	for k, v := range ms {
		out[k] = v
	}
	return out
}

// loadToSave is load for a change: a file that can't be read now is not
// saved over.
func (m *Manager) loadToSave() (map[string]Machine, error) {
	m.lastKnown = false // a change reads the file itself, never the copy kept
	ms, err := m.load()
	if err != nil {
		return nil, fmt.Errorf("machines.json can't be read now, so it is left as it is: %w", err)
	}
	return ms, nil
}

// save writes machines.json whole, owner-only, through filestore.
func (m *Manager) save(ms map[string]Machine) error {
	b, err := json.MarshalIndent(ms, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.Path), 0o700); err != nil {
		return err
	}
	if err := filestore.Write(m.Path, b); err != nil {
		return err
	}
	m.last, m.migratedOnLoad = copyMachines(ms), false
	m.noteFile()
	m.lanStale() // lan.go: the members' index is read again
	return nil
}

// put keeps a machine in machines.json. A machine new here, or with
// another CA, has the feed sent again from every machine (Feed.Refetch):
// entries it wrote that were left out, its writer unknown, come in now.
func (m *Manager) put(x Machine) error {
	m.mu.Lock()
	ms, err := m.loadToSave()
	if err != nil {
		m.mu.Unlock()
		return err
	}
	old, had := ms[x.Name]
	ms[x.Name], _ = migrated(x)
	err = m.save(ms)
	m.mu.Unlock()
	if err == nil && (!had || old.CA != x.CA) && m.Feed != nil {
		if rerr := m.Feed.Refetch(); rerr != nil {
			log.Printf("node: the shared feed isn't asked for again after %s joined: %v", x.Name, rerr)
		}
	}
	return err
}

// edit changes name's entry in machines.json with fn, under the same lock
// as put; fn returns false to leave it as it is. ok: name is there and fn
// changed it.
func (m *Manager) edit(name string, fn func(*Machine) bool) (x Machine, ok bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ms, err := m.loadToSave()
	if err != nil {
		return Machine{}, false, err
	}
	x, had := ms[name]
	if !had || !fn(&x) {
		return x, false, nil
	}
	ms[name] = x
	return x, true, m.save(ms)
}

func (m *Manager) drop(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	ms, err := m.loadToSave()
	if err != nil {
		return err
	}
	delete(ms, name)
	return m.save(ms)
}

// dropUnfinished drops a machine whose join never finished, only if it
// still has no certificate here (checked under m.mu: a join/finish may
// have just given it one).
func (m *Manager) dropUnfinished(name string) (dropped bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ms, err := m.loadToSave()
	if err != nil {
		return false, err
	}
	if x, ok := ms[name]; !ok || x.Cert != "" {
		return false, nil
	}
	delete(ms, name)
	return true, m.save(ms)
}

// SetAddress changes where a machine is reached (its address changed): the
// addresses it answered at before are forgotten; what it announces stays,
// and its next hello says it again.
func (m *Manager) SetAddress(name, address string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	ms, err := m.loadToSave()
	if err != nil {
		return err
	}
	x, ok := ms[name]
	if !ok {
		return fmt.Errorf("no machine called %q", name)
	}
	x.Address, x.Known = address, []string{address}
	ms[name] = x
	return m.save(ms)
}

// Self is this machine's name.
func (m *Manager) Self() string { return m.Name }

// LastSeen is when the machine last made a request here (its device record).
func (m *Manager) LastSeen(name string) time.Time {
	if d, ok := m.Devices.Get(name); ok {
		return d.LastSeen
	}
	return time.Time{}
}

func (m *Manager) audit(device, action string, code int, detail string) {
	m.Audit.Log(devices.AuditEntry{Device: device, Action: action, Status: code, Detail: detail})
}

// errorf is an error with the text the other side or the CLI shows.
func errorf(format string, a ...any) error { return fmt.Errorf(format, a...) }
