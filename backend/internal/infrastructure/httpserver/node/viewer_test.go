package node

import (
	"net/http"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
)

// What another machine says when it refuses is its own words: the reason
// comes from the status, and the words are cut and cleaned.
func TestViewRefusal(t *testing.T) {
	for _, c := range []struct {
		code   int
		body   string
		reason string
	}{
		{http.StatusForbidden, `{"error":"viewing is off on garage","reason":"off"}`, ViewOff},
		{http.StatusForbidden, `{"error":"studio is no longer in this workspace"}`, ViewRefused},
		{http.StatusUnauthorized, `{"error":"wrong password","left":4}`, ViewWrong},
		{http.StatusUnauthorized, `{"error":"the view ended","why":"idle"}`, ViewEnded},
		{http.StatusTooManyRequests, `{"error":"locked","retryAfter":900}`, ViewLocked},
		{http.StatusNotFound, `404 page not found`, ViewOld},
		{http.StatusBadRequest, `{"error":"a view can't read \"x\""}`, ViewNoRead},
		{http.StatusBadGateway, `{"error":"garage: settings can't be read now"}`, ViewRefused},
		{http.StatusInternalServerError, ``, ViewRefused},
	} {
		if got := viewRefusal("garage", c.code, []byte(c.body)); got.Reason != c.reason || got.Message == "" {
			t.Errorf("%d %s: %+v", c.code, c.body, got)
		}
	}
	// It can't claim more tries than there are, or a negative wait.
	if got := viewRefusal("garage", http.StatusUnauthorized, []byte(`{"left":9000}`)); got.Left != viewpass.MaxTries {
		t.Errorf("left: %d", got.Left)
	}
	if got := viewRefusal("garage", http.StatusTooManyRequests, []byte(`{"retryAfter":-5}`)); got.RetryAfter <= 0 {
		t.Errorf("retryAfter: %d", got.RetryAfter)
	}
	long := `{"error":"` + strings.Repeat("a", 5000) + `\u001b[31m\n<script>"}`
	got := viewRefusal("garage", http.StatusBadGateway, []byte(long))
	if len(got.Message) > 220 || strings.ContainsAny(got.Message, "\x1b\n") {
		t.Errorf("a long refusal: %d bytes", len(got.Message))
	}
	if got := cleanText("ok\x00\x1b[2Jé text", 40); got != "ok[2J text" {
		t.Errorf("cleanText: %q", got)
	}
}

func TestViewWord(t *testing.T) {
	yes, no := true, false
	if viewWord(nil) != CanViewOld || viewWord(&yes) != CanViewOn || viewWord(&no) != CanViewOff {
		t.Error("viewWord")
	}
}
