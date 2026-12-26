package claude

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/pricing"
	"github.com/brushknight/agents-deck/backend/internal/domain/redact"
	"github.com/brushknight/agents-deck/backend/internal/domain/results"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
)

// One tail call reads up to maxChunks × maxRead (1 GiB): a whole long
// session in one go, without holding it all in memory at once.
const (
	maxRead   = 8 << 20
	maxChunks = 128
)

type line struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	GitBranch string `json:"gitBranch"`
	AITitle   string `json:"aiTitle"`
	Custom    string `json:"customTitle"`
	Prompt    string `json:"lastPrompt"` // a "last-prompt" line: the session's latest prompt
	IsAPIErr  bool   `json:"isApiErrorMessage"`
	ErrKind   string `json:"error"`  // on an API error: rate_limit, server_error, …
	Effort    string `json:"effort"` // the reasoning effort of an assistant turn (low … max)
	Timestamp string `json:"timestamp"`
	IsMeta    bool   `json:"isMeta"`                    // text Claude Code adds for itself (command caveats, reminders)
	Sidechain bool   `json:"isSidechain"`               // a subagent's message
	Summary   bool   `json:"isCompactSummary"`          // the summary a compaction leaves: not a prompt
	ShownOnly bool   `json:"isVisibleInTranscriptOnly"` // shown in the transcript, never sent to the model
	// A message from another session (peer.go): who sent it, not its text.
	// Raw, so a shape this doesn't know never costs the rest of the line.
	Origin     json.RawMessage `json:"origin"`
	Attachment json.RawMessage `json:"attachment"`
	Message    *struct {
		ID         string          `json:"id"`
		Model      string          `json:"model"`
		StopReason string          `json:"stop_reason"`
		Content    json.RawMessage `json:"content"`
		Usage      *struct {
			Input      int64 `json:"input_tokens"`
			Output     int64 `json:"output_tokens"`
			CacheRead  int64 `json:"cache_read_input_tokens"`
			CacheWrite int64 `json:"cache_creation_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

// LimitHit, when set, gets each usage limit hit a transcript records ("You've
// hit your Fable limit · resets …"): the transcript, the message and when it
// was written. Set once, before transcripts are read.
var LimitHit func(transcript, text string, at time.Time)

// Tail is what the transcript gained since tail, read and parsed without
// touching any agent: its Apply folds usage, model, branch, Claude's own
// title, a watched session's last prompt and API errors into the agent it
// was read for. It is ReadTail.
func Tail(transcript string, tail sessions.TranscriptTail) TailRead {
	return ReadTail(transcript, tail)
}

// catchUp reads the transcript lines appended since e's tail and folds them
// into e, in one go: ReadTail, then ApplyTail.
func catchUp(e *sessions.Entry) bool {
	return ApplyTail(e, ReadTail(e.Transcript, e.TranscriptTail))
}

// TailRead is what a transcript gained since a tail: read and parsed by
// ReadTail before the store's lock is taken, so that ApplyTail only folds
// the outcome in under it, quickly. A whole transcript (after a restart, for
// a new agent) is read the same way: the lock is never held while a
// transcript is read or parsed.
type TailRead struct {
	path  string
	start sessions.TranscriptTail // where the read began (its usage left out)
	end   sessions.TranscriptTail // where it ended; its usage is what the read saw
	whole bool                    // read from the start: end's usage is all of it
	read  bool                    // something was read (or the file was cut): ApplyTail moves the tail on
	got   readOut
}

// readOut is what the lines read mean for the agent, folded in by
// ApplyTail. Only the latest of each counts, as a line-by-line fold would
// leave it.
type readOut struct {
	active     time.Time       // the latest activity
	ended      []turnAnswer    // the replies the last few finished turns left, as written
	answer     *turnAnswer     // the latest of them that leaves text, finished (nil: none)
	branch     string          // the latest git branch ("" = none seen)
	aiTitle    string          // Claude's latest title ("" = none seen)
	custom     *string         // the latest custom title (nil: none seen)
	prompt     string          // the latest "last-prompt" ("" = none seen)
	compacted  bool            // a compaction finished
	usage      bool            // an API message with usage was read
	lastErr    json.RawMessage // the latest API error, nil once a real reply follows it
	replied    bool            // a real reply was read
	over       bool            // the latest message of the main conversation ends a turn
	lastCtx    int64
	lastModel  string
	lastEffort string
	peers      []Peer    // messages from other sessions (only when PeerMessage is set)
	limits     []limitAt // usage limit hits (only when LimitHit is set)
	tokens     model.Tokens
	cost       float64 // whole reads: the totals of end's usage
}

// keepEnded is how many of the last finished turns' replies a read keeps:
// the latest that is more than Markdown rules and fences becomes the answer.
const keepEnded = 4

type limitAt struct {
	text string
	at   time.Time
}

// ReadTail reads what the transcript at path gained since tail, and parses
// it, without touching any agent: up to maxChunks chunks, a chunk in memory
// at a time.
func ReadTail(path string, tail sessions.TranscriptTail) TailRead {
	tail.Usage = nil
	r := TailRead{path: path, start: tail}
	if path == "" {
		return r
	}
	f, err := os.Open(path)
	if err != nil {
		return r
	}
	defer f.Close()
	end := tail
	st, err := f.Stat()
	switch {
	case err != nil || st.Size() < tail.Offset:
		end = sessions.TranscriptTail{} // cut or replaced: read it again from the start
	case st.Size() == tail.Offset:
		return r
	}
	if _, err := f.Seek(end.Offset, io.SeekStart); err != nil {
		return r
	}
	r.read, r.whole = true, end.Offset == 0
	r.got = scanLines(&end, func() []byte {
		buf, _ := io.ReadAll(io.LimitReader(f, maxRead))
		return buf
	})
	for i := len(r.got.ended) - 1; i >= 0; i-- { // the latest that leaves any text
		if a, ok := r.got.ended[i].finish(); ok {
			r.got.answer = &a
			break
		}
	}
	r.got.ended = nil
	if r.whole {
		r.got.tokens, r.got.cost = end.Totals(pricing.Cost)
	}
	r.end = end
	return r
}

// fits reports whether r was read for e as it is now: the same transcript,
// from the same place in it.
func (r TailRead) fits(e *sessions.Entry) bool {
	return r.path != "" && e.Transcript == r.path && e.TranscriptTail.Same(r.start)
}

// ApplyTail folds r into the agent it was read for. A read taken at
// another place or of another transcript than the agent's now (a hook read
// it meanwhile, or the session changed) is dropped: the next read takes it.
// Nothing is read or parsed here.
func ApplyTail(e *sessions.Entry, r TailRead) bool {
	if !r.read || !r.fits(e) {
		return false
	}
	// API errors are judged on the whole read, not line by line: re-reading a
	// transcript after a restart must not replay an old error and its recovery
	// into a status ("recovered: running") for a turn that ended long ago.
	wasErr := e.A.Status == model.Error
	e.TranscriptTail.Take(r.end, r.whole)
	o := r.got
	changed := o.usage
	if e.MarkActive(o.active) {
		changed = true
	}
	if o.answer != nil && o.answer.put(e) {
		changed = true
	}
	if PeerMessage != nil {
		for _, p := range o.peers {
			PeerMessage(e, p)
		}
	}
	if LimitHit != nil {
		for _, h := range o.limits {
			LimitHit(e.Transcript, h.text, h.at)
		}
	}
	if o.branch != "" && o.branch != e.A.Branch {
		e.A.Branch, changed = o.branch, true
	}
	// The compaction finished (also caught by SessionStart "compact").
	if o.compacted && EndCompact(e) {
		changed = true
	}
	if o.aiTitle != "" && o.aiTitle != e.A.AITitle {
		e.A.AITitle, changed = o.aiTitle, true
	}
	// A watched session runs without the deck's hooks, so the
	// UserPromptSubmit hook never sets its last prompt: take Claude's own
	// record of it. Hooked agents keep the hook's.
	if o.prompt != "" && (e.LiveTTY != "" || e.LiveAttach != "") {
		if p := clip(oneLine(model.PromptFileNames(paths.Telegram(), o.prompt)), model.LastPromptMax); p != e.A.LastPrompt { // names, then redacted, then cut, as the store keeps it
			e.A.LastPrompt, changed = p, true
		}
	}
	if o.custom != nil && *o.custom != e.CustomTitle {
		e.CustomTitle, changed = *o.custom, true
	}
	switch {
	case o.lastErr != nil: // the read ends on an API error
		e.Apply(agent.Failed)
		e.A.Error = &model.ErrInfo{Message: apiErrorText(o.lastErr)}
		changed = true
	case wasErr && o.replied: // recovered: a real reply arrived after the error
		if o.over {
			e.Apply(agent.Done) // ...and the turn it belonged to is over
		} else {
			e.Apply(agent.Working)
		}
		changed = true
	}
	if o.lastEffort != "" && o.lastEffort != e.A.Effort {
		e.A.Effort, changed = o.lastEffort, true
	}
	if o.lastModel != "" {
		e.A.Model = o.lastModel
		e.A.ModelLabel = pricing.Label(o.lastModel)
		e.A.Context = model.Context{Used: o.lastCtx, Window: pricing.Window(o.lastModel)}
		if o.lastCtx > e.A.Context.Window { // e.g. a 1M beta on a model we think is 200k
			e.A.Context.Window = 1_000_000
		}
	}
	if changed {
		if r.whole {
			e.A.Tokens, e.A.CostUSD = o.tokens, o.cost // summed by ReadTail, outside the lock
		} else {
			e.A.Tokens, e.A.CostUSD = e.TranscriptTail.Totals(pricing.Cost)
		}
		e.A.Title = e.DisplayTitle() // names follow Claude's titles live
	}
	return changed
}

// scanLines reads chunks from next (until it returns none) from t on,
// moving t along (offset, partial line, usage, the reply so far), and says
// what the lines mean for the agent. Catch up in one call, chunk by chunk,
// so the board never shows the numbers of half-read history (a restart
// re-reads from the start).
func scanLines(t *sessions.TranscriptTail, next func() []byte) readOut {
	var o readOut
	for range maxChunks {
		buf := next()
		if len(buf) == 0 {
			break
		}
		t.Offset += int64(len(buf))
		data := append([]byte(t.Pending), buf...)
		last := bytes.LastIndexByte(data, '\n')
		if last < 0 {
			t.Pending = string(data)
			continue
		}
		t.Pending = string(data[last+1:])

		sc := bufio.NewScanner(bytes.NewReader(data[:last]))
		sc.Buffer(make([]byte, 64<<10), 16<<20)
		for sc.Scan() {
			var l line
			if json.Unmarshal(sc.Bytes(), &l) != nil {
				continue
			}
			if at, ok := l.activeAt(); ok && at.After(o.active) {
				o.active = at
			}
			if decides, ends := l.turnState(); decides {
				o.over = ends
				if a, ok := followAnswer(t, l, ends); ok {
					if len(o.ended) == keepEnded {
						o.ended = append(o.ended[:0], o.ended[1:]...)
					}
					o.ended = append(o.ended, a)
				}
			}
			if PeerMessage != nil {
				if p, ok := l.peer(); ok {
					o.peers = append(o.peers, p)
				}
			}
			if l.GitBranch != "" {
				o.branch = l.GitBranch
			}
			switch l.Type {
			case "system":
				if l.Subtype == "compact_boundary" {
					o.compacted = true
				}
			case "ai-title":
				if l.AITitle != "" {
					o.aiTitle = l.AITitle
				}
			case "last-prompt":
				if l.Prompt != "" {
					o.prompt = l.Prompt
				}
			case "custom-title":
				c := l.Custom
				o.custom = &c
			case "assistant":
				if l.Message == nil {
					continue
				}
				if l.IsAPIErr {
					o.lastErr = l.Message.Content
					if l.ErrKind == "rate_limit" && LimitHit != nil {
						if at, err := time.Parse(time.RFC3339Nano, l.Timestamp); err == nil {
							o.limits = append(o.limits, limitAt{blockText(l.Message.Content), at})
						}
					}
					continue
				}
				if l.Message.Usage == nil || l.Message.ID == "" || l.Message.Model == "<synthetic>" {
					continue
				}
				o.lastErr, o.replied, o.usage = nil, true, true
				u := l.Message.Usage
				t.SetUsage(l.Message.ID, l.Message.Model, model.Tokens{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite})
				o.lastCtx = u.Input + u.CacheRead + u.CacheWrite
				o.lastModel = l.Message.Model
				if l.Effort != "" {
					o.lastEffort = l.Effort
				}
			}
		}
	}
	return o
}

// followAnswer follows the reply of the turn in progress, for a line of the main
// conversation: the text of the latest API message, which becomes the
// agent's LastAnswer when the line ends the turn. A message that only calls
// tools leaves no text, so what counts is the text after the last tool call.
// Any message sent to it (your prompt, a tool's result, an interrupt) starts
// over: an interrupted turn leaves no answer, and the one before it stays.
// It returns the answer a turn that ended left, if any.
func followAnswer(t *sessions.TranscriptTail, l line, ends bool) (turnAnswer, bool) {
	if l.Type == "user" { // your prompt, a tool's result or an interrupt
		t.Answer, t.AnswerID = "", ""
		return turnAnswer{}, false
	}
	if l.IsAPIErr || l.Message.Model == "<synthetic>" {
		return turnAnswer{}, false
	}
	text := replyText(l.Message.Content)
	switch {
	case l.Message.ID == "" || l.Message.ID != t.AnswerID:
		t.Answer, t.AnswerID = text, l.Message.ID
	case text != "":
		t.Answer = strings.TrimSpace(t.Answer + "\n\n" + text) // one message, written a block per line
	}
	if at, err := time.Parse(time.RFC3339Nano, l.Timestamp); err == nil && text != "" {
		t.AnswerAt = at
	}
	if !ends {
		return turnAnswer{}, false
	}
	return takeAnswer(t)
}

// turnAnswer is the reply a finished turn left: redacted and cut, and when it
// was written (zero: not known).
type turnAnswer struct {
	text  string
	at    time.Time
	links []string // the https links it gave (finish)
}

// takeAnswer ends the reply so far: the answer it leaves, as written
// (finish makes it what the store keeps), when it has any text.
func takeAnswer(t *sessions.TranscriptTail) (turnAnswer, bool) {
	a := turnAnswer{text: t.Answer, at: t.AnswerAt}
	t.Answer, t.AnswerID = "", ""
	return a, strings.TrimSpace(a.text) != ""
}

// finish makes a's text plain, then redacted, then cut, as the store keeps
// it; false when no text is left. A catch-up does it once, for the last
// answers only, not for every turn in the transcript.
func (a turnAnswer) finish() (turnAnswer, bool) {
	plain := model.AnswerPlain(a.text)
	if plain == "" {
		return a, false
	}
	a.links = results.Kept(a.text)
	a.text = redact.Clip(plain, model.LastAnswerMax) // redacted before the cut
	return a, true
}

// put makes a (finished) the agent's LastAnswer. It reports whether that changed.
func (a turnAnswer) put(e *sessions.Entry) bool {
	// The store keeps the answer redacted, so compare it so.
	if redact.String(a.text) == e.A.LastAnswer && a.at.Equal(e.A.LastAnswerAt) && slices.Equal(a.links, e.A.Results) {
		return false
	}
	e.A.LastAnswer, e.A.LastAnswerAt, e.A.Results = a.text, a.at, a.links
	if e.A.LastAnswerAt.IsZero() {
		e.A.LastAnswerAt = Now()
	}
	return true
}

// CommitAnswer makes the reply of the turn that just ended the agent's
// LastAnswer, when it has any text. It reports whether that changed.
func CommitAnswer(e *sessions.Entry) bool {
	a, ok := takeAnswer(&e.TranscriptTail)
	if ok {
		a, ok = a.finish()
	}
	return ok && a.put(e)
}

// replyText is the text of an assistant message's text blocks (thinking and
// tool calls left out).
func replyText(content json.RawMessage) string {
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		var s string
		_ = json.Unmarshal(content, &s)
		return strings.TrimSpace(s)
	}
	var parts []string
	for _, b := range blocks {
		if t := strings.TrimSpace(b.Text); b.Type == "text" && t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n\n")
}

// activeAt is when a line counts as the agent's activity: a message sent to
// it (your prompt, a tool's result) or received from it (a reply, a tool
// call). Everything else in a transcript does not count: titles, summaries,
// snapshots, hook and system notes, text Claude Code adds for itself
// (isMeta), and subagents' messages.
func (l line) activeAt() (time.Time, bool) {
	if l.Type != "user" && l.Type != "assistant" || l.IsMeta || l.Sidechain || l.Message == nil {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, l.Timestamp)
	return t, err == nil
}

// turnState is what a line means for the turn in progress: whether it is a
// message of the main conversation (decides), and whether the turn is over
// once it is the latest one (ends): Claude's final reply, an API error that
// stopped the turn, or a turn interrupted with Esc, which runs no hook.
// Text Claude Code adds for itself, a compaction's summary and subagents'
// messages decide nothing.
func (l line) turnState() (decides, ends bool) {
	if l.Type != "user" && l.Type != "assistant" || l.Message == nil || l.IsMeta || l.Sidechain || l.Summary || l.ShownOnly {
		return false, false
	}
	if l.Type == "assistant" {
		return true, l.Message.StopReason == "end_turn" || l.IsAPIErr
	}
	return true, interruptText(l.Message.Content)
}

// interruptText reports whether a user message is Claude Code's note that
// you interrupted the turn ("[Request interrupted by user]", "… for tool use]").
func interruptText(content json.RawMessage) bool {
	if !bytes.Contains(content, []byte("[Request interrupted by user")) {
		return false
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	_ = json.Unmarshal(content, &blocks) // a typed prompt is a plain string: not an interrupt
	for _, b := range blocks {
		if b.Type == "text" && strings.HasPrefix(b.Text, "[Request interrupted by user") {
			return true
		}
	}
	return false
}

// blockText is the first text block of a message's content.
func blockText(content json.RawMessage) string {
	var blocks []struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(content, &blocks)
	for _, b := range blocks {
		if t := strings.TrimSpace(b.Text); t != "" {
			return t
		}
	}
	return ""
}

func apiErrorText(content json.RawMessage) string {
	var blocks []struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(content, &blocks)
	for _, b := range blocks {
		if t := strings.TrimSpace(b.Text); t != "" {
			t = strings.TrimPrefix(t, "API Error: ")
			return lower(clip(oneLine(t), 120)) // redacted before the cut and the lower case
		}
	}
	return "api error"
}
