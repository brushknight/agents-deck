package project

import (
	"bytes"
	"errors"
	"log"
	"os"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// refusingStarter: the agent gets ready, or not, as ready says.
type refusingStarter struct {
	fakeStarter
	ready error
}

func (f *refusingStarter) WaitReady(string, time.Duration) error { return f.ready }

// What became of a first prompt after a project start is in the log, in the
// words docs/protocol.md gives: "first prompt not sent" and why (the agent
// quit, or the send failed), or "first prompt queued" and why. A prompt
// typed in at once logs nothing here (the queue logs it).
func TestFirstPromptIsLogged(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	flags := log.Flags()
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(os.Stderr); log.SetFlags(flags) })
	s := Started{ID: "a1", Project: "made-up-shop", Prompt: "Made-up task."}
	starting := func(st Starter) *Book { return NewBook(newFakeRepo(), newFakeMachine(), func() Starter { return st }) }
	now := func(prompt.SendMode) (string, error) { return "", nil }
	starting(&refusingStarter{ready: apperrors.ErrAgentExited}).FirstPrompt(s, now, agentsvc.FirstQueue{})
	starting(&refusingStarter{}).FirstPrompt(s, func(prompt.SendMode) (string, error) { return "", errors.New("no terminal") }, agentsvc.FirstQueue{})
	starting(&refusingStarter{ready: errors.New("not ready")}).FirstPrompt(s, func(prompt.SendMode) (string, error) { return "q1", nil }, agentsvc.FirstQueue{})
	starting(&refusingStarter{}).FirstPrompt(s, now, agentsvc.FirstQueue{})
	want := "project made-up-shop: agent a1: first prompt not sent: " + apperrors.ErrAgentExited.Error() + "\n" +
		"project made-up-shop: agent a1: first prompt not sent: no terminal\n" +
		"project made-up-shop: agent a1: first prompt queued: it wasn't ready in 1m0s: the first prompt is queued (q1) and goes in once the agent is idle\n"
	if buf.String() != want {
		t.Fatalf("log:\n%s\nwant:\n%s", buf.String(), want)
	}
}
