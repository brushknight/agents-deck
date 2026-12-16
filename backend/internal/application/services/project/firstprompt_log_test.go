package project

import (
	"bytes"
	"errors"
	"log"
	"os"
	"testing"
	"time"
)

// refusingStarter: the agent never gets ready, or refuses the prompt.
type refusingStarter struct {
	fakeStarter
	ready, prompt error
}

func (f *refusingStarter) WaitReady(string, time.Duration) error { return f.ready }
func (f *refusingStarter) Prompt(string, string, bool) error     { return f.prompt }

// A first prompt that can't be sent after a project start says so in the
// log, in the words docs/protocol.md gives: "first prompt not sent".
func TestFirstPromptNotSentIsLogged(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	flags := log.Flags()
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(os.Stderr); log.SetFlags(flags) })
	s := Started{ID: "a1", Project: "made-up-shop", Prompt: "Made-up task."}
	starting := func(st Starter) *Book { return NewBook(newFakeRepo(), newFakeMachine(), func() Starter { return st }) }
	starting(&refusingStarter{ready: errors.New("not ready in a minute")}).FirstPrompt(s)
	starting(&refusingStarter{prompt: errors.New("busy")}).FirstPrompt(s)
	want := "project made-up-shop: agent a1: first prompt not sent: not ready in a minute\n" +
		"project made-up-shop: agent a1: first prompt not sent: busy\n"
	if buf.String() != want {
		t.Fatalf("log:\n%s\nwant:\n%s", buf.String(), want)
	}
}
