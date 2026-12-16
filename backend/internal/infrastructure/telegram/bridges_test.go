package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
)

// List and Change are what Settings sends through the bus; ServeHTTP is
// the same calls on the unix socket. A bot token arrives only in Change's
// body: no answer and no refusal carries it, whether the Bot API takes it
// or not.
func TestListAndChange(t *testing.T) {
	f := newFake(t)
	h := newService(t, f)
	ctx := context.Background()

	_, err := h.Change(ctx, strings.NewReader("{"))
	var no *apperrors.Refusal
	if !errors.As(err, &no) || no.Status != 400 || !strings.HasPrefix(no.Reason, `body must be {"op": "setup"|`) {
		t.Errorf("bad body: %v", err)
	}
	_, err = h.Change(ctx, strings.NewReader(`{"op":"link","agent":"m4x8z1"}`))
	if !errors.As(err, &no) || no.Status != 400 || no.Reason != "no Telegram bridge yet: agentctl telegram setup" {
		t.Errorf("before setup: %v", err)
	}
	_, err = h.Change(ctx, strings.NewReader(`{"op":"setup","token":"999:made-up-wrong-token"}`))
	if !errors.As(err, &no) || no.Status != 400 || strings.Contains(no.Reason, "made-up-wrong-token") {
		t.Errorf("wrong token: %v", err)
	}
	out, err := h.Change(ctx, strings.NewReader(`{"op":"setup","token":"`+testToken+`"}`))
	b, _ := json.Marshal(out)
	if err != nil || strings.Contains(string(b), testToken) || !strings.Contains(string(b), `"pairCode":"`) {
		t.Fatalf("setup: %s %v", b, err)
	}
	if _, err := h.Change(ctx, strings.NewReader(`{"op":"setup","bridge":"two","token":"`+testToken+`"}`)); !errors.As(err, &no) ||
		no.Status != 409 || strings.Contains(no.Reason, testToken) {
		t.Errorf("the same bot twice: %v", err)
	}

	// List is GET's answer, byte for byte.
	for _, q := range []string{"", "?bridge=default", "?bridge=other", "?recent=1"} {
		code, got := h.do(t, "GET", q)
		bridge, recent := "", false
		if q == "?bridge=default" {
			bridge = "default"
		} else if q == "?bridge=other" {
			bridge = "other"
		}
		recent = q == "?recent=1"
		want, _ := json.Marshal(h.List(bridge, recent))
		if code != 200 || strings.TrimSpace(got) != string(want) || strings.Contains(got, testToken) {
			t.Errorf("GET %s: %d\n%s\nwant\n%s", q, code, got, want)
		}
	}
	if b, _ := json.Marshal(h.List("other", false)); string(b) != `{"bridges":null}` {
		t.Errorf("no such bridge: %s", b)
	}
	out, err = h.Change(ctx, strings.NewReader(`{"op":"remove"}`))
	if b, _ := json.Marshal(out); err != nil || string(b) != `{"id":"default","on":false,"inbox":""}` {
		t.Errorf("remove: %s %v", b, err)
	}
}
