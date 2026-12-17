package admin

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// While a job writes to a board, a call that would write to it too is
// refused with 409 and the running job's id, which the page follows
// (pages/boardActions.js: a 409 with "job" opens that job's progress).
func TestBusyAnswerNamesTheJob(t *testing.T) {
	r := newRig(t)
	r.fl.block = true
	r.do(t, "POST", "/admin/v1/ports/cu.usbmodem9001/register", "")
	_, out := r.do(t, "POST", "/admin/v1/ports/cu.usbmodem9001/flash", `{"board":"t4s3"}`)
	id, _ := out["id"].(string)
	if id == "" {
		t.Fatalf("flash: %v", out)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if j, _ := r.a.jobs.get(id); j.Stage == "write" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the flash never wrote")
		}
	}
	defer func() {
		r.a.jobs.book().Cancel(id)
		r.waitJob(t, id)
	}()
	for _, c := range []struct{ path, body string }{
		{"/admin/v1/ports/cu.usbmodem9001/flash", `{"board":"t4s3","source":"local"}`},
		{"/admin/v1/ports/cu.usbmodem9001/install-file", `{"file":"0123456789abcdef"}`},
	} {
		req := httptest.NewRequest("POST", c.path, strings.NewReader(c.body))
		w := httptest.NewRecorder()
		r.h.ServeHTTP(w, req)
		want := `{"error":"the service is writing to this board right now","job":"` + id + `"}` + "\n"
		if w.Code != 409 || w.Body.String() != want {
			t.Errorf("%s: %d %s", c.path, w.Code, w.Body.String())
		}
	}
}
