// Package codex shows sessions of the Codex app (and Codex CLI) on the board,
// read-only and without any wrapper or login: thread names come from Codex's
// own state database (~/.codex/state_*.sqlite, opened read-only through the
// system sqlite3), live status from each thread's rollout log
// (~/.codex/sessions/…/rollout-*.jsonl). Without a sqlite3 program (Windows
// has none) the threads come from the rollout logs alone, without the names
// given in the app.
package codex

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/redact"
	"github.com/brushknight/agents-deck/backend/internal/domain/results"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/proc"
)

// Home is Codex's data folder.
func Home() string {
	if d := os.Getenv("CODEX_HOME"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".codex")
}

// Thread is one row of Codex's threads table.
type Thread struct {
	ID          string `json:"id"`
	RolloutPath string `json:"rollout_path"`
	Cwd         string `json:"cwd"`
	Title       string `json:"title"`
	Name        string `json:"name"`
	Branch      string `json:"git_branch"`
	Model       string `json:"model"`
	UpdatedAtMs int64  `json:"updated_at_ms"`
}

// stateDB is the newest state_<n>.sqlite (the number is a schema version).
func stateDB() string {
	m, _ := filepath.Glob(filepath.Join(Home(), "state_*.sqlite"))
	sort.Strings(m)
	if len(m) == 0 {
		return ""
	}
	return m[len(m)-1]
}

// RecentThreads lists unarchived threads updated within window, newest first.
// An error says nothing about Codex's threads (the list couldn't be read
// now): the caller keeps what it had (daemon.WatchCodex).
func RecentThreads(window time.Duration) ([]Thread, error) {
	db := stateDB()
	if db == "" {
		return nil, nil
	}
	bin := sqlite3()
	if bin == "" { // no sqlite3 (Windows, a minimal Linux): the rollout logs alone
		return RolloutThreads(window)
	}
	return readThreads(bin, db, time.Now().Add(-window))
}

// RolloutThreads lists the threads from Codex's rollout logs alone, as
// RecentThreads does without sqlite3.
func RolloutThreads(window time.Duration) ([]Thread, error) {
	return rolloutThreads(filepath.Join(Home(), "sessions"), window, time.Now())
}

// readThreads reads the threads table of db with sqlite3 (bin), read-only.
//
// Codex keeps db in WAL mode. While no Codex process has it open, its -wal
// and -shm files are gone, and a read-only open can't make them: sqlite3
// fails with SQLITE_CANTOPEN (exit status 14). With no -wal file there is
// nothing outside db itself, so db is read as immutable then, which needs
// neither file. A writer that opens db meanwhile makes a -wal first: when
// one is there after the read, or db changed during it, the read is done
// again the usual way, so an answer from before a write isn't taken.
func readThreads(bin, db string, since time.Time) ([]Thread, error) {
	q := "select id, rollout_path, cwd, coalesce(title,'') as title, coalesce(name,'') as name, " +
		"coalesce(git_branch,'') as git_branch, coalesce(model,'') as model, coalesce(updated_at_ms,0) as updated_at_ms " +
		"from threads where coalesce(archived,0)=0 and coalesce(updated_at_ms,0) >= " + itoa(since.UnixMilli()) +
		" order by updated_at_ms desc limit 32"
	if before, ok := unwritten(db); ok {
		ts, err := query(bin, immutable(db), q)
		if after, still := unwritten(db); err == nil && still && after == before {
			return ts, nil
		}
	}
	return query(bin, db, q)
}

// dbState is what tells a change of db: its size and time.
type dbState struct {
	size int64
	mod  time.Time
}

// unwritten: db has no -wal file (no writer has it open), and its state.
func unwritten(db string) (dbState, bool) {
	if _, err := os.Lstat(db + "-wal"); !errors.Is(err, fs.ErrNotExist) {
		return dbState{}, false
	}
	st, err := os.Stat(db)
	if err != nil {
		return dbState{}, false
	}
	return dbState{st.Size(), st.ModTime()}, true
}

// immutable is db as a read-only, immutable URI: no -wal or -shm is read
// or made.
func immutable(db string) string {
	p := filepath.ToSlash(db)
	if !strings.HasPrefix(p, "/") { // C:/... on Windows
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p, RawQuery: "mode=ro&immutable=1"}).String()
}

func query(bin, db, q string) ([]Thread, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-readonly", "-json", db, q)
	proc.Tidy(cmd)
	out, err := proc.Timed(cmd, (*exec.Cmd).Output)
	if err != nil {
		return nil, err
	}
	var ts []Thread
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	return ts, json.Unmarshal(out, &ts)
}

// AgentID derives a stable board id ([a-z0-9]{6}) from a Codex thread id.
func AgentID(threadID string) string {
	sum := sha256.Sum256([]byte("codex:" + threadID))
	return "x" + hex.EncodeToString(sum[:])[:5]
}

// DisplayTitle: the user's name for the thread, else Codex's title, else the folder.
func (t Thread) DisplayTitle() string {
	switch {
	case t.Name != "":
		return t.Name
	case t.Title != "":
		return t.Title
	}
	return filepath.Base(t.Cwd)
}

const maxRead = 8 << 20

type rolloutLine struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

// activeAt is when a rollout line counts as the thread's activity: a
// message from you or the model, a tool call or its result. Context,
// token counts and instructions don't count.
func activeAt(l rolloutLine, p payload) (time.Time, bool) {
	if l.Type != "response_item" {
		return time.Time{}, false
	}
	switch p.Type {
	case "message":
		if p.Role != "user" && p.Role != "assistant" {
			return time.Time{}, false
		}
	case "function_call", "custom_tool_call", "function_call_output", "custom_tool_call_output":
	default:
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, l.Timestamp)
	return t, err == nil
}

type payload struct {
	Type   string `json:"type"`
	Name   string `json:"name"`
	Input  string `json:"input"`
	Args   string `json:"arguments"`
	Role   string `json:"role"`
	Model  string `json:"model"`
	Window int64  `json:"model_context_window"`
	// LastMessage is the model's final message of the turn, on task_complete.
	LastMessage string `json:"last_agent_message"`
	Info        *struct {
		Total struct {
			Input  int64 `json:"input_tokens"`
			Cached int64 `json:"cached_input_tokens"`
			Output int64 `json:"output_tokens"`
		} `json:"total_token_usage"`
		Last struct {
			Input int64 `json:"input_tokens"`
		} `json:"last_token_usage"`
		Window int64 `json:"model_context_window"`
	} `json:"info"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

// Source reports Codex threads through the sessions port: what each
// thread's rollout log gained (Tail), folded in under the store's lock
// (TailRead.Apply).
type Source struct{}

var _ sessions.Source = Source{}

// Read is Tail.
func (Source) Read(transcript string, tail sessions.TranscriptTail) sessions.Report {
	return Tail(transcript, tail)
}

// TailRead is what a rollout log gained since an offset, read by Tail
// before the store's lock is taken; Apply folds it in under the lock.
type TailRead struct {
	path  string
	from  int64  // the offset it was read from
	reset bool   // the file is shorter than from (cut or replaced): read from 0
	moved bool   // at is where the read starts (else nothing was read)
	at    int64  // the offset of data's first byte
	first bool   // read from the start of the log: history, not news
	data  []byte // nil: nothing new
}

// Tail reads what the rollout log at transcript gained since tail, up to
// one chunk, without touching any agent. A long log read for the first time
// is read from its last chunk on.
func Tail(transcript string, tail sessions.TranscriptTail) TailRead {
	r := TailRead{path: transcript, from: tail.Offset}
	f, err := os.Open(transcript)
	if err != nil {
		return r
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return r
	}
	at := tail.Offset
	if st.Size() < at {
		r.reset, at = true, 0
	}
	if st.Size() == at {
		return r
	}
	r.first = at == 0
	skipPartial := false
	if r.first && st.Size() > maxRead {
		// Long threads grow rollouts past a gigabyte. Status, model and the
		// (cumulative) token counts all come from recent lines, so start at
		// the tail instead of replaying the whole history.
		at, skipPartial = st.Size()-maxRead, true
	}
	r.moved, r.at = true, at
	if _, err := f.Seek(at, io.SeekStart); err != nil {
		return r
	}
	buf, _ := io.ReadAll(io.LimitReader(f, maxRead))
	if skipPartial {
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			return r
		}
		r.at += int64(i + 1)
		buf = buf[i+1:]
	}
	r.data = buf
	return r
}

// Apply folds the rollout lines read into the agent they were read for. A
// read taken at another offset or of another log than the agent's now is
// dropped: the next read takes it.
func (r TailRead) Apply(e *sessions.Entry) bool {
	if r.path == "" || e.Transcript != r.path || e.Offset != r.from {
		return false
	}
	if r.reset {
		e.TranscriptTail.Reset()
	}
	if !r.moved {
		return false
	}
	e.Offset = r.at
	if r.data == nil {
		return false
	}
	e.Offset += int64(len(r.data))
	data := append([]byte(e.Pending), r.data...)
	last := bytes.LastIndexByte(data, '\n')
	if last < 0 {
		e.Pending = string(data)
		return false
	}
	e.Pending = string(data[last+1:])

	sc := bufio.NewScanner(bytes.NewReader(data[:last]))
	sc.Buffer(make([]byte, 64<<10), 32<<20)
	changed := false
	for sc.Scan() {
		var l rolloutLine
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		var p payload
		if json.Unmarshal(l.Payload, &p) != nil {
			continue
		}
		if t, ok := activeAt(l, p); ok && e.MarkActive(t) {
			changed = true
		}
		at, _ := time.Parse(time.RFC3339Nano, l.Timestamp)
		changed = apply(e, l.Type, p, at, r.first) || changed
	}
	return changed
}

func apply(e *sessions.Entry, kind string, p payload, at time.Time, replay bool) bool {
	// Read from the start of the log, the lines are history: a status they
	// set started when the line was written, not now.
	var when time.Time
	if replay {
		when = at
	}
	switch kind {
	case "turn_context":
		if p.Model != "" {
			e.A.Model, e.A.ModelLabel = p.Model, strings.TrimPrefix(p.Model, "gpt-")
			return true
		}
	case "event_msg":
		switch p.Type {
		case "task_started":
			e.ApplyAt(agent.Working, when)
			e.A.Unseen = false
			if p.Window > 0 {
				e.A.Context.Window = p.Window
			}
			return true
		case "task_complete":
			e.ApplyAt(agent.Done, when)
			// A turn that finished before we started watching isn't news.
			e.A.Unseen = !replay
			finishAnswer(e, p.LastMessage, at)
			return true
		case "turn_aborted":
			e.ApplyAt(agent.Done, when)
			e.Answer = "" // an interrupted turn leaves no answer: the one before stays
			return true
		case "token_count":
			if p.Info == nil {
				return false
			}
			e.A.Tokens = model.Tokens{Input: p.Info.Total.Input - p.Info.Total.Cached, CacheRead: p.Info.Total.Cached, Output: p.Info.Total.Output}
			if p.Info.Last.Input > 0 { // the closing count of a turn reports 0
				e.A.Context.Used = p.Info.Last.Input
			}
			if p.Info.Window > 0 {
				e.A.Context.Window = p.Info.Window
			}
			return true
		}
	case "response_item":
		switch p.Type {
		case "message":
			if p.Role == "assistant" { // the turn's reply so far: its latest message
				if t := replyText(p); t != "" {
					e.Answer, e.AnswerAt = t, at
				}
				return false
			}
			if p.Role != "user" {
				return false
			}
			e.Answer = "" // a new turn
			for i := len(p.Content) - 1; i >= 0; i-- {
				t := strings.TrimSpace(p.Content[i].Text)
				if t != "" && !strings.HasPrefix(t, "<") {
					e.A.LastPrompt = clip(strings.Join(strings.Fields(model.PromptFileNames(paths.Telegram(), t)), " "), model.LastPromptMax) // names before the cut
					e.A.Turns++
					return true
				}
			}
		case "function_call", "custom_tool_call":
			return toolCall(e, p, when)
		case "function_call_output", "custom_tool_call_output":
			if e.A.Status == model.Waiting {
				e.ApplyAt(agent.Working, when) // the question was answered
				return true
			}
		case "reasoning":
			if e.A.Status == model.Running && e.A.Activity != nil {
				e.A.Activity = nil // thinking between tools
				return true
			}
		}
	}
	return false
}

// finishAnswer makes the reply of the turn that just ended the agent's
// LastAnswer: the final message task_complete carries, or else the latest
// message the model wrote in the turn. A turn with no text keeps the answer
// before it.
func finishAnswer(e *sessions.Entry, last string, at time.Time) {
	text := e.Answer
	if strings.TrimSpace(last) != "" {
		text = last
	}
	if at.IsZero() {
		at = e.AnswerAt
	}
	e.Answer = ""
	if t := redact.Clip(model.AnswerPlain(text), model.LastAnswerMax); t != "" {
		e.A.LastAnswer, e.A.LastAnswerAt, e.A.Results = t, at, results.Kept(text)
	}
}

// replyText is the text of a model message (output_text parts).
func replyText(p payload) string {
	var parts []string
	for _, c := range p.Content {
		if t := strings.TrimSpace(c.Text); t != "" && c.Type != "input_text" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n\n")
}

// toolCall maps Codex tools onto the board's activity vocabulary.
func toolCall(e *sessions.Entry, p payload, when time.Time) bool {
	arg := p.Input
	if arg == "" {
		arg = p.Args
	}
	switch p.Name {
	case "request_user_input_async", "request_user_input":
		e.ApplyAt(agent.Asked, when)
		e.A.Waiting = &model.Prompt{ID: e.NextPromptID(), Kind: "input", Title: question(arg), Context: "answer in the Codex app"}
		return true
	case "wait", "sleep":
		return false
	case "apply_patch":
		e.ApplyAt(agent.Working, when)
		e.A.Activity = &model.Activity{Tool: "Edit", Detail: "apply patch"}
	case "exec", "shell", "exec_command", "js":
		e.ApplyAt(agent.Working, when)
		e.A.Activity = &model.Activity{Tool: "Bash", Detail: clip(firstLine(arg), 160)}
	default:
		e.ApplyAt(agent.Working, when)
		e.A.Activity = &model.Activity{Tool: p.Name}
	}
	return true
}

func question(arg string) string {
	var in map[string]any
	if json.Unmarshal([]byte(arg), &in) == nil {
		for _, k := range []string{"question", "prompt", "message", "title"} {
			if s, ok := in[k].(string); ok && s != "" {
				return clip(s, 200)
			}
		}
	}
	return "codex is asking you something"
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.Join(strings.Fields(s), " ")
}

// clip is s redacted, then cut to n runes ("…" last): a cut through a secret
// leaves its start too short for redaction to know.
func clip(s string, n int) string {
	return redact.Clip(s, n)
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [24]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
