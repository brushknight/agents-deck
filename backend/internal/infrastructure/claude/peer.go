package claude

import (
	"encoding/json"
	"regexp"
	"strconv"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
)

// Peer is a message another Claude session sent this one (Claude Code's
// SendMessage between sessions), as the receiver's transcript records it:
// who sent it and when, never what it said.
type Peer struct {
	ID   string    // Claude Code's message id: the same message read twice has the same one
	PID  int       // the sender's process id (its socket is named after it)
	Name string    // the sender's session name, as it gave it ("" = none)
	At   time.Time // when the receiver's transcript recorded it
}

// PeerMessage, when set, gets each message from another session that a
// transcript records. It is called while the store is locked: it must not
// call the store. Set once, before transcripts are read.
var PeerMessage func(e *sessions.Entry, p Peer)

// peerOrigin is the "origin" Claude Code writes on a message from another
// session: on a user turn (delivered between turns), or on a queued_command
// attachment (delivered during a turn). Only these fields are read: the
// message's text is never.
type peerOrigin struct {
	Kind        string `json:"kind"` // "peer"
	From        string `json:"from"` // uds:<folder>/<pid>.sock
	VerifiedPID int    `json:"verifiedPeerPid"`
	MsgID       string `json:"msg_id"`
	Name        string `json:"name"`
}

// peerAttachment is the part of an "attachment" line read for peers.
type peerAttachment struct {
	Type   string      `json:"type"` // "queued_command"
	Origin *peerOrigin `json:"origin"`
}

// peerFromRe is the sender's address: a unix socket named after its process.
var peerFromRe = regexp.MustCompile(`^uds:/[^\s"<>]*/([1-9][0-9]{0,9})\.sock$`)

// peer reads a message from another session out of a transcript line. It is
// strict: anything that isn't exactly Claude Code's format (as of 2.1) is
// no message, because the format is Claude Code's own and may change.
func (l line) peer() (Peer, bool) {
	if l.Sidechain {
		return Peer{}, false
	}
	var o *peerOrigin
	switch l.Type {
	case "user":
		if len(l.Origin) == 0 || json.Unmarshal(l.Origin, &o) != nil {
			return Peer{}, false
		}
	case "attachment":
		var a peerAttachment
		if len(l.Attachment) == 0 || json.Unmarshal(l.Attachment, &a) != nil || a.Type != "queued_command" {
			return Peer{}, false
		}
		o = a.Origin
	}
	if o == nil || o.Kind != "peer" || !IsSessionID(o.MsgID) {
		return Peer{}, false
	}
	m := peerFromRe.FindStringSubmatch(o.From)
	if m == nil {
		return Peer{}, false
	}
	pid, err := strconv.Atoi(m[1])
	if err != nil || o.VerifiedPID != 0 && o.VerifiedPID != pid {
		return Peer{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, l.Timestamp)
	if err != nil {
		return Peer{}, false
	}
	return Peer{ID: o.MsgID, PID: pid, Name: o.Name, At: at.UTC()}, true
}
