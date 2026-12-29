package node

// The outbox: calls for another machine wait on disk until it is reachable,
// then go out in order, one key each. Everything is sent, with no review
// step. The receiving machine remembers each key it ran, so a call
// sent twice (the connection dropped before the answer came back) runs once,
// and the second time gets the first answer. Which calls may wait here is
// the away rule's to say (domain/machine.MayWait); a call waits 24 h at most
// (dropExpired). This moves opaque calls.
//
// On disk, under the data folder:
//
//	outbox/<machine>/<seq>.json          a call waiting, oldest first
//	outbox/<machine>/results/<key>.json  its answer, kept for the caller (ResultTTL)
//	outbox-seen/<machine>.json           keys this machine ran for <machine>, with the answers

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	resultsport "github.com/brushknight/agents-deck/backend/internal/application/ports/out/results"
	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
	machinerule "github.com/brushknight/agents-deck/backend/internal/domain/machine"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// Tunable.
var (
	DeliverBatch = 50                 // calls per delivery request
	ResultTTL    = 24 * time.Hour     // answers are kept this long for their callers
	SeenTTL      = 7 * 24 * time.Hour // a receiver remembers keys this long,
	SeenMax      = 10000              // and at most this many per sender
	// MaxWaiting is the most calls that wait for one machine: one more is
	// refused, saying how to make room.
	MaxWaiting = 500
)

type outboxes struct {
	omu      sync.Mutex                 // this machine's outboxes
	rmu      sync.Mutex                 // calls coming in: one batch at a time
	inflight map[string]map[string]bool // machine → keys being sent now
	// queued is how many calls wait for each machine, counted from the
	// outbox's file names when first asked (or after a call left it), so
	// a count never reads the calls themselves. Under omu.
	queued map[string]int
	// reading is how many repeatable calls (parts of an archive) each
	// machine has running here now, at most MaxReads. Under readMu.
	readMu  sync.Mutex
	reading map[string]int
	// seenFailed: the last save of which calls from a machine ran failed
	// (said once, until one works). Under rmu.
	seenFailed map[string]bool
	// writeSeen writes the seen file; nil is writeJSONFile (tests: a save
	// that fails once).
	writeSeen func(path string, v any) error
	// Dir is the data folder (outbox/ and outbox-seen/ go in it).
	Dir string
	// Exec runs a call that came from another machine (from: its device):
	// the machine service checks it with the scope of who asked there, and
	// the API's route for it runs it. nil refuses.
	Exec func(from devices.Device, c machines.Call) (int, []byte)
	// ReadResults answers a read of one of this machine's agents' results
	// that another machine (from: its device) sent (POST /node/v1/results):
	// the status and JSON body. nil refuses.
	ReadResults func(ctx context.Context, from devices.Device, r resultsport.Request) (int, []byte)
}

func (m *Manager) outboxDir(name string) string { return filepath.Join(m.Dir, "outbox", name) }

// Enqueue keeps a call for a machine and wakes its link. It returns the call
// with its key and place.
func (m *Manager) Enqueue(machine, by, method, path string, body []byte) (machines.Call, error) {
	k := make([]byte, 8)
	if _, err := rand.Read(k); err != nil {
		return machines.Call{}, err
	}
	return m.enqueue(machine, machines.Call{Key: hex.EncodeToString(k), By: by, Method: method, Path: path, Body: body})
}

// enqueue keeps c (its key, who asked and their scope, the call) for a
// machine, numbered after the calls waiting.
func (m *Manager) enqueue(machine string, c machines.Call) (machines.Call, error) {
	if _, ok := m.Get(machine); !ok {
		return machines.Call{}, fmt.Errorf("no machine called %q", machine)
	}
	if m.Dir == "" {
		return machines.Call{}, errNoDir
	}
	m.omu.Lock()
	dir := m.outboxDir(machine)
	if n := m.count(machine); n >= MaxWaiting {
		m.omu.Unlock()
		return machines.Call{}, errorf("%d calls already wait for %s: cancel some with agentctl machines cancel, or wait until it is back", n, machine)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		m.omu.Unlock()
		return machines.Call{}, err
	}
	c.Seq, c.At = m.nextSeq(dir), m.clock().UTC()
	err := writeJSONFile(filepath.Join(dir, fmt.Sprintf("%012d.json", c.Seq)), c)
	if err == nil {
		m.queued[machine]++
	}
	m.omu.Unlock()
	if err != nil {
		return machines.Call{}, err
	}
	m.Wake(machine)
	return c, nil
}

// nextSeq is one after the newest call waiting (or answered: seq numbers
// never go back while calls wait), from the file names. omu held.
func (m *Manager) nextSeq(dir string) int64 {
	var hi int64
	for _, n := range callFiles(dir) {
		var s int64
		if _, err := fmt.Sscanf(n, "%012d.json", &s); err == nil {
			hi = max(hi, s)
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "seq")); err == nil {
		var n int64
		_, _ = fmt.Sscan(string(b), &n)
		hi = max(hi, n)
	}
	_ = filestore.Write(filepath.Join(dir, "seq"), []byte(fmt.Sprint(hi+1)))
	return hi + 1
}

// callFiles is the names of the calls waiting in dir (not read).
func callFiles(dir string) []string {
	ents, _ := os.ReadDir(dir)
	var out []string
	for _, e := range ents {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			out = append(out, e.Name())
		}
	}
	return out
}

// count is how many calls wait for a machine, kept in memory (queued):
// counted from the file names when not known. omu held.
func (m *Manager) count(machine string) int {
	if n, ok := m.queued[machine]; ok {
		return n
	}
	if m.queued == nil {
		m.queued = map[string]int{}
	}
	n := len(callFiles(m.outboxDir(machine)))
	m.queued[machine] = n
	return n
}

// recount forgets a machine's count: a call left its outbox. omu held.
func (m *Manager) recount(machine string) { delete(m.queued, machine) }

// waiting reads a machine's waiting calls, oldest first. omu held.
func (m *Manager) waiting(dir string) []machines.Call {
	ents, _ := os.ReadDir(dir)
	var out []machines.Call
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		var c machines.Call
		path := filepath.Join(dir, e.Name())
		b, err := os.ReadFile(path)
		if err != nil {
			continue // can't be read now: it stays, and is read again next time
		}
		if err := json.Unmarshal(b, &c); err != nil {
			// A call that doesn't parse would wait for ever, never sent,
			// never reported and never cleared: set aside and said, once.
			bad := filestore.SetAside(path, err)
			log.Printf("node: a waiting call for %s can't be read, so it won't be sent: %v (kept as %s)", filepath.Base(dir), bad.Err, bad.Aside)
			m.queued = nil // counted again from the files
			continue
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

// Waiting is the calls waiting for a machine, oldest first.
func (m *Manager) Waiting(machine string) []machines.Call {
	m.omu.Lock()
	defer m.omu.Unlock()
	m.dropExpired(machine)
	return m.waiting(m.outboxDir(machine))
}

// dropExpired takes out the calls that waited longer than the away rule's
// limit (domain/machine.WaitLimit, 24 h), unsent. Each gets an answer under
// its key, as if the other machine had said 504, so the caller can still
// read what became of it (agentctl machines waiting). It runs whenever the
// outbox is read or delivered, so a call never goes out late, even after a
// restart. omu held.
func (m *Manager) dropExpired(machine string) {
	dir := m.outboxDir(machine)
	now := m.clock()
	for _, c := range m.waiting(dir) {
		if now.Sub(c.At) <= machinerule.WaitLimit || m.inflight[machine][c.Key] {
			continue
		}
		b, _ := json.Marshal(map[string]string{"error": machine + " was out of reach for 24 h, so this call was not sent"})
		_ = os.MkdirAll(filepath.Join(dir, "results"), 0o700)
		_ = writeJSONFile(filepath.Join(dir, "results", c.Key+".json"), machines.Answer{Key: c.Key, Code: http.StatusGatewayTimeout, Body: b, At: now.UTC()})
		if os.Remove(filepath.Join(dir, fmt.Sprintf("%012d.json", c.Seq))) == nil {
			m.recount(machine)
			log.Printf("node: a call for %s waited 24 h and was dropped, unsent: %s %s, key %s", machine, c.Method, c.Path, c.Key)
		}
	}
}

// Pending is how many calls wait for a machine: the count kept in memory,
// so it reads no call (calls past 24 h go when the outbox is next read or
// delivered, as before).
func (m *Manager) Pending(machine string) int {
	m.omu.Lock()
	defer m.omu.Unlock()
	return m.count(machine)
}

// Cancel takes a call back before it goes. false: it went already (or is
// going now), or there's no such call.
func (m *Manager) Cancel(machine, key string) bool {
	m.omu.Lock()
	defer m.omu.Unlock()
	if m.inflight[machine][key] {
		return false
	}
	dir := m.outboxDir(machine)
	for _, c := range m.waiting(dir) {
		if c.Key == key {
			m.recount(machine)
			return os.Remove(filepath.Join(dir, fmt.Sprintf("%012d.json", c.Seq))) == nil
		}
	}
	return false
}

// Answers is a machine's recent answers to this machine's calls, newest first.
func (m *Manager) Answers(machine string) []machines.Answer {
	dir := filepath.Join(m.outboxDir(machine), "results")
	ents, _ := os.ReadDir(dir)
	var out []machines.Answer
	for _, e := range ents {
		var a machines.Answer
		if b, err := os.ReadFile(filepath.Join(dir, e.Name())); err == nil && json.Unmarshal(b, &a) == nil {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out
}

// Result is the other machine's answer to a call, once it came.
func (m *Manager) Result(machine, key string) (machines.Answer, bool) {
	var a machines.Answer
	b, err := os.ReadFile(filepath.Join(m.outboxDir(machine), "results", key+".json"))
	if err != nil || json.Unmarshal(b, &a) != nil {
		return machines.Answer{}, false
	}
	return a, true
}

// deliver sends a machine's waiting calls, in order, in batches, until none
// wait or a request fails (they stay, and go on the next try).
func (m *Manager) deliver(ctx context.Context, name string) {
	for ctx.Err() == nil {
		m.omu.Lock()
		m.dropExpired(name)
		calls := m.waiting(m.outboxDir(name))
		if len(calls) > DeliverBatch {
			calls = calls[:DeliverBatch]
		}
		if m.inflight == nil {
			m.inflight = map[string]map[string]bool{}
		}
		m.inflight[name] = map[string]bool{}
		for _, c := range calls {
			m.inflight[name][c.Key] = true
		}
		m.omu.Unlock()
		if len(calls) == 0 {
			return
		}
		answers, err := m.send(ctx, name, calls)
		// An introduction's answer carries a token for the new member: it
		// goes into that member's outbox first (introduce.go; Enqueue takes
		// omu). Only then is the introduction taken out of this outbox, so a
		// stop in between sends it again, and the other machine runs it again
		// (introductions may run twice) with a new token. One whose token
		// couldn't be passed on stays, and goes again.
		stays := map[string]bool{}
		for _, a := range answers {
			for _, c := range calls {
				if c.Key == a.Key && c.Path == introducePath && !m.introduced(name, c, a) {
					stays[c.Key] = true
				}
			}
		}
		m.omu.Lock()
		dir := m.outboxDir(name)
		_ = os.MkdirAll(filepath.Join(dir, "results"), 0o700)
		done := 0
		for _, a := range answers {
			if stays[a.Key] {
				continue
			}
			kept := a
			for _, c := range calls {
				if c.Key == a.Key {
					kept = scrubToken(c, a)
					_ = os.Remove(filepath.Join(dir, fmt.Sprintf("%012d.json", c.Seq)))
					m.recount(name)
				}
			}
			_ = writeJSONFile(filepath.Join(dir, "results", a.Key+".json"), kept)
			done++
		}
		m.inflight[name] = nil
		pruneResults(filepath.Join(dir, "results"), m.clock())
		m.omu.Unlock()
		answers = answers[:done]
		if err != nil || len(answers) < len(calls) {
			return
		}
	}
}

func (m *Manager) send(ctx context.Context, name string, calls []machines.Call) ([]machines.Answer, error) {
	c, x, err := m.linkClient(name)
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var out struct{ Answers []machines.Answer }
	resp, err := post(cctx, c, "https://"+x.Address+"/node/v1/outbox", map[string]any{"calls": calls}, &out)
	m.answered(name, resp)
	return out.Answers, err
}

// ServeOutbox: POST /node/v1/outbox from a node: its calls for this
// machine, run in order; a key seen before gets its first answer again.
func (m *Manager) ServeOutbox(w http.ResponseWriter, r *http.Request, from devices.Device) {
	var in struct{ Calls []machines.Call }
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json")
		return
	}
	m.rmu.Lock() // one batch at a time keeps the order
	defer m.rmu.Unlock()
	var out []machines.Answer
	if seen, err := m.loadSeen(from.Name); err == nil {
		for _, c := range in.Calls {
			a, err := m.runOnce(from, seen, c)
			if err != nil {
				break // it and the rest stay in the sender's outbox, for the next try
			}
			out = append(out, a)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"answers": out})
}

// ServeAct: POST /node/v1/act from a node: one call, now (the owner was
// reachable). The same keys as the outbox, so a call that was sent live,
// timed out, and then went through the outbox runs once.
func (m *Manager) ServeAct(w http.ResponseWriter, r *http.Request, from devices.Device) {
	var c machines.Call
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&c); err != nil || c.Key == "" {
		writeErr(w, http.StatusBadRequest, "bad json")
		return
	}
	var a machines.Answer
	var err error
	if machinerule.Repeatable(c.Path) {
		// A part of an archive: run at once, beside other calls, and kept
		// nowhere (it is safe to run twice); at most MaxReads at a time
		// from one machine, so it can't fill this one's memory.
		if !m.startRead(from.Name) {
			b, _ := json.Marshal(map[string]string{"error": m.Name + " is sending " + from.Name + " as many parts as it can now: try again in a moment"})
			writeJSON(w, http.StatusOK, machines.Answer{Key: c.Key, Code: http.StatusServiceUnavailable, Body: b, At: m.clock().UTC()})
			return
		}
		a, err = m.runRepeatable(from, c)
		m.endRead(from.Name)
	} else {
		m.rmu.Lock()
		var seen map[string]machines.Answer
		seen, err = m.loadSeen(from.Name)
		if err == nil {
			a, err = m.runOnce(from, seen, c)
		}
		m.rmu.Unlock()
	}
	switch {
	case errors.Is(err, errNotTrusted):
		writeErr(w, http.StatusForbidden, m.Name+" no longer has "+from.Name+" in its workspace, or not with this certificate")
	case err != nil:
		// Not run: the sender keeps it in its outbox, with the same key.
		writeErr(w, http.StatusServiceUnavailable, "this machine can't keep which calls ran now: try again later")
	default:
		writeJSON(w, http.StatusOK, a)
	}
}

// runOnce runs a call from a machine at most once (Risk 12). Its key is
// kept on disk as started before it runs, and with its answer after it ran;
// a key seen before gets its answer again. A key kept as started but never
// answered is a call this machine was running when it stopped: it may have
// run, so it is not run again, and its answer says so (unsure).
//
// Before each call, the machine is looked up again by its certificate: one
// removed or revoked while a batch runs gets no more calls run
// (errNotTrusted), and one whose scope was narrowed runs the rest with the
// narrower scope. errNotKept: the key couldn't be kept, so the call didn't
// run, and the sender keeps it for another try. rmu held.
func (m *Manager) runOnce(from devices.Device, seen map[string]machines.Answer, c machines.Call) (machines.Answer, error) {
	if m.Devices != nil {
		d, ok := m.Devices.ByCertSerial(from.CertSerial)
		if !ok || d.Kind != devices.Node || d.Name != from.Name {
			return machines.Answer{}, errNotTrusted
		}
		from = d
	}
	if machinerule.Repeatable(c.Path) {
		return m.runRepeatable(from, c) // safe twice: not kept
	}
	if nodeCall(c.Path) {
		// An introduction runs again when it is sent again, and isn't kept
		// in the seen file: it is safe to run twice (a new token; a token
		// passed on twice is kept once), and its answer holds a token that
		// is kept nowhere in the clear (introduce.go).
		code, body := m.runNodeCall(from, c)
		a := machines.Answer{Key: c.Key, Code: code, At: m.clock().UTC()}
		if json.Valid(body) {
			a.Body = body
		}
		return a, nil
	}
	if a, ok := seen[c.Key]; ok {
		if a.Code == 0 {
			a = m.unsure(c.Key)
			seen[c.Key] = a
			_ = m.saveSeen(from.Name, seen)
		}
		return a, nil
	}
	seen[c.Key] = machines.Answer{Key: c.Key, At: m.clock().UTC()} // started: no code yet
	if m.saveSeen(from.Name, seen) != nil {
		delete(seen, c.Key)
		return machines.Answer{}, errNotKept
	}
	code, body := http.StatusNotImplemented, []byte(`{"error":"this machine runs no calls from others"}`)
	if m.Exec != nil {
		code, body = m.Exec(from, c)
	}
	a := machines.Answer{Key: c.Key, Code: code, At: m.clock().UTC()}
	if json.Valid(body) {
		a.Body = body
	}
	seen[c.Key] = a
	// A failed save leaves the key as started: after a restart the call
	// gets unsure, never a second run.
	_ = m.saveSeen(from.Name, seen)
	return a, nil
}

var (
	// errNotKept: which calls ran couldn't be read or kept, so the call
	// didn't run.
	errNotKept = errors.New("which calls ran can't be kept now")
	// errNotTrusted: the machine is no longer a machine of this workspace
	// (removed, revoked, or joined again with another certificate).
	errNotTrusted = errors.New("not a machine of this workspace")
)

// runRepeatable runs a call that changes nothing (machinerule.Repeatable)
// from a machine, checked again by its certificate as runOnce does, and
// keeps neither its key nor its answer.
func (m *Manager) runRepeatable(from devices.Device, c machines.Call) (machines.Answer, error) {
	if m.Devices != nil {
		d, ok := m.Devices.ByCertSerial(from.CertSerial)
		if !ok || d.Kind != devices.Node || d.Name != from.Name {
			return machines.Answer{}, errNotTrusted
		}
		from = d
	}
	code, body := http.StatusNotImplemented, []byte(`{"error":"this machine runs no calls from others"}`)
	if m.Exec != nil {
		code, body = m.Exec(from, c)
	}
	a := machines.Answer{Key: c.Key, Code: code, At: m.clock().UTC()}
	if json.Valid(body) {
		a.Body = body
	}
	return a, nil
}

// MaxReads is the most repeatable calls (parts of an archive, up to
// handover.MaxChunk each) one machine may have running here at once.
// One more is answered 503, and the machine asking tries again.
const MaxReads = 4

// startRead takes one of machine's MaxReads places; false: none is free.
func (m *Manager) startRead(machine string) bool {
	m.readMu.Lock()
	defer m.readMu.Unlock()
	if m.reading[machine] >= MaxReads {
		return false
	}
	if m.reading == nil {
		m.reading = map[string]int{}
	}
	m.reading[machine]++
	return true
}

// endRead gives back a place startRead took.
func (m *Manager) endRead(machine string) {
	m.readMu.Lock()
	defer m.readMu.Unlock()
	if m.reading[machine]--; m.reading[machine] <= 0 {
		delete(m.reading, machine)
	}
}

// unsure is the answer to a call this machine was running when it stopped.
func (m *Manager) unsure(key string) machines.Answer {
	b, _ := json.Marshal(map[string]string{"error": m.Name + " stopped while it ran this call, so it may have run: it was not run again"})
	return machines.Answer{Key: key, Code: http.StatusConflict, Body: b, At: m.clock().UTC()}
}

// ActTimeout is how long a live call waits for the other machine's answer.
var ActTimeout = 30 * time.Second

// MaxActAnswer is the most the answer to a part of a handover's archive
// (machinerule.Repeatable) may take: the largest part
// (handover.MaxChunk), base64 in JSON in the answer, with room to spare.
// Every other live call's answer takes at most MaxCallAnswer. A longer
// answer doesn't read.
const (
	MaxActAnswer  = handover.MaxChunk/3*4 + 2<<20
	MaxCallAnswer = 1 << 20
)

// answerLimit is the most the answer to a live call to path may take.
func answerLimit(path string) int64 {
	if machinerule.Repeatable(path) {
		return MaxActAnswer
	}
	return MaxCallAnswer
}

// Forward runs a call on another machine: now, over this machine's dial,
// when it is reachable. When it isn't (or the live call doesn't run), a
// call that may wait (the away rule, domain/machine.MayWait) waits in the
// outbox, with the same key so it can't run twice; queued is the waiting
// call and its place in line. One that may not wait is not kept:
// *machines.OutOfReach, saying why.
func (m *Manager) Forward(ctx context.Context, machine string, call machines.Call, wait bool) (a machines.Answer, queued *machines.Call, position int, err error) {
	k := make([]byte, 8)
	if _, err := rand.Read(k); err != nil {
		return machines.Answer{}, nil, 0, err
	}
	call.Key = hex.EncodeToString(k)
	why := machinerule.Away
	// A call that may wait goes behind the ones already waiting, never past
	// them: the machine shows as reachable again (its heartbeat answered)
	// before the outbox has been sent, and a live call then would overtake
	// the older queued prompts.
	if m.reachable(machine) && !(wait && m.Pending(machine) > 0) {
		var done bool
		a, done, why = m.act(ctx, machine, call)
		if done {
			return a, nil, 0, nil
		}
	}
	if !wait {
		since := time.Time{}
		if why == machinerule.Away {
			since = m.awaySince(machine)
		}
		return machines.Answer{}, nil, 0, &machines.OutOfReach{Machine: machine, Since: since, Why: why}
	}
	c, err := m.enqueue(machine, call)
	if err != nil {
		return machines.Answer{}, nil, 0, err
	}
	return machines.Answer{}, &c, m.Pending(machine), nil
}

// act sends one call live (POST /node/v1/act). done: the other machine
// answered for the call, and a is that answer; that includes a refusal
// such as its 403 when this machine is no longer in its workspace, which
// goes back to the caller as it is. Else why says what happened, which
// decides the words for a call that may not wait:
//   - the request never left (no connection, TLS failed): Away;
//   - it left and no answer came back in time (or not one that reads): NoAnswer,
//     it may have run there;
//   - the machine said 503, it can't keep which calls ran: NotKept, it did not run.
func (m *Manager) act(ctx context.Context, machine string, call machines.Call) (a machines.Answer, done bool, why machinerule.Why) {
	c, x, err := m.linkClient(machine)
	if err != nil {
		return a, false, machinerule.Away
	}
	call.At = m.clock().UTC()
	b, err := json.Marshal(call)
	if err != nil {
		return a, false, machinerule.Away
	}
	cctx, cancel := context.WithTimeout(ctx, ActTimeout)
	defer cancel()
	var wrote atomic.Bool
	cctx = httptrace.WithClientTrace(cctx, &httptrace.ClientTrace{WroteRequest: func(httptrace.WroteRequestInfo) { wrote.Store(true) }})
	req, _ := http.NewRequestWithContext(cctx, http.MethodPost, "https://"+x.Address+"/node/v1/act", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		if wrote.Load() {
			return a, false, machinerule.NoAnswer
		}
		return a, false, machinerule.Away
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, answerLimit(call.Path)))
	switch {
	case err != nil:
		return a, false, machinerule.NoAnswer
	case resp.StatusCode == http.StatusServiceUnavailable:
		return a, false, machinerule.NotKept
	case resp.StatusCode >= 300:
		a = machines.Answer{Key: call.Key, Code: resp.StatusCode, At: m.clock().UTC()}
		if json.Valid(body) {
			a.Body = body
		}
		return a, true, 0
	}
	if json.Unmarshal(body, &a) != nil {
		return machines.Answer{}, false, machinerule.NoAnswer
	}
	return a, true, 0
}

// awaySince is when this machine last reached name, while it can't; zero
// while it can.
func (m *Manager) awaySince(name string) time.Time {
	m.lmu.Lock()
	defer m.lmu.Unlock()
	if p := m.peer(name); !p.reachable {
		return p.awaySince
	}
	return time.Time{}
}

func (m *Manager) seenPath(from string) string {
	return filepath.Join(m.Dir, "outbox-seen", from+".json")
}

// loadSeen reads which calls from a machine ran. A file that doesn't parse
// is set aside and the machine starts over (filestore.ReadJSONKeep). One that
// can't be read now stays as it is, and the error is errNotKept: no call
// runs until it reads again, since a call that ran must not run twice.
func (m *Manager) loadSeen(from string) (map[string]machines.Answer, error) {
	seen := map[string]machines.Answer{}
	if o, err := filestore.Load(m.seenPath(from), &seen); o == filestore.NotNow {
		log.Printf("node: calls from %s: which ran can't be read now: %v", from, briefErr(err))
		return nil, errNotKept
	}
	if seen == nil {
		seen = map[string]machines.Answer{}
	}
	return seen, nil
}

// saveSeen keeps the keys of SeenTTL, at most SeenMax (the newest). A
// failure is logged once until a save works again.
func (m *Manager) saveSeen(from string, seen map[string]machines.Answer) error {
	now := m.clock()
	var keys []string
	for k, a := range seen {
		if now.Sub(a.At) > SeenTTL {
			delete(seen, k)
			continue
		}
		keys = append(keys, k)
	}
	if len(keys) > SeenMax {
		sort.Slice(keys, func(i, j int) bool { return seen[keys[i]].At.Before(seen[keys[j]].At) })
		for _, k := range keys[:len(keys)-SeenMax] {
			delete(seen, k)
		}
	}
	if m.Dir == "" {
		return errNoDir
	}
	_ = os.MkdirAll(filepath.Dir(m.seenPath(from)), 0o700)
	write := m.writeSeen
	if write == nil {
		write = writeJSONFile
	}
	err := write(m.seenPath(from), seen)
	switch {
	case err != nil && !m.seenFailed[from]:
		// Before a call: it doesn't run. After it: it stays started, and
		// after a restart it gets unsure, not a second run.
		if m.seenFailed == nil {
			m.seenFailed = map[string]bool{}
		}
		m.seenFailed[from] = true
		log.Printf("node: calls from %s: keeping which ran failed: %v", from, briefErr(err))
	case err == nil && m.seenFailed[from]:
		delete(m.seenFailed, from)
		log.Printf("node: calls from %s: kept again", from)
	}
	return err
}

// briefErr is err with a file's base name for its full path: the service
// log names no folders.
func briefErr(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return &fs.PathError{Op: pe.Op, Path: filepath.Base(pe.Path), Err: pe.Err}
	}
	return err
}

func pruneResults(dir string, now time.Time) {
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if fi, err := e.Info(); err == nil && now.Sub(fi.ModTime()) > ResultTTL {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// writeJSONFile writes v as compact JSON, whole and owner-only, through
// filestore: a crash leaves the old file or the new one.
func writeJSONFile(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return filestore.Write(path, b)
}

// Act runs a call on another machine now, over this machine's dial, and
// gives its answer; it never waits in the outbox. A machine out of reach,
// or a live call that doesn't get through, is an error and nothing is
// kept: the caller says so and may ask again. The key is fresh, so the
// other machine runs it at most once.
func (m *Manager) Act(ctx context.Context, machine string, call machines.Call) (machines.Answer, error) {
	k := make([]byte, 8)
	if _, err := rand.Read(k); err != nil {
		return machines.Answer{}, err
	}
	call.Key = hex.EncodeToString(k)
	if !m.reachable(machine) {
		return machines.Answer{}, &machines.OutOfReach{Machine: machine, Since: m.awaySince(machine), Why: machinerule.Away}
	}
	// The same live call as Forward's (act), never the outbox: what
	// happened (it never left, no answer came, it couldn't be kept) is in
	// the error for the caller's words.
	a, done, why := m.act(ctx, machine, call)
	if !done {
		since := time.Time{}
		if why == machinerule.Away {
			since = m.awaySince(machine)
		}
		return machines.Answer{}, &machines.OutOfReach{Machine: machine, Since: since, Why: why}
	}
	return a, nil
}
