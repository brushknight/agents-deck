package main

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"

	rule "github.com/brushknight/agents-deck/backend/internal/domain/attach"
	wire "github.com/brushknight/agents-deck/backend/internal/infrastructure/attach"
)

// The End frame's words come from the other machine and attachRemote prints
// them with fmt.Printf on the user's main screen, after the alt screen and
// raw mode are gone: they must not carry escape sequences.
func TestAttachWordsFromTheOtherMachineAreClean(t *testing.T) {
	sr, sw := io.Pipe()
	go func() {
		_ = wire.WriteFrame(sw, wire.HelloFrame(wire.HelloBody{Machine: "attic", Agent: "k3f9a2", Title: "x\x1b]0;t\a", Typing: false}))
		_ = wire.WriteFrame(sw, wire.EndFrame("bye\x1b]52;c;aGFja2Vk\a\x1b[2J"))
	}()
	why, hello := viewStream(sr, io.Discard, strings.NewReader(""), &bytes.Buffer{}, rule.View, make(chan [2]int))
	if strings.ContainsRune(why, 0x1b) || strings.ContainsRune(listName(hello.Title), 0x1b) {
		t.Errorf("escape from the other machine reaches the main screen: why=%q title=%q", why, listName(hello.Title))
	}
	if why != "bye]52;c;aGFja2Vk[2J" || hello.Title != "x]0;t" {
		t.Errorf("why=%q title=%q", why, hello.Title)
	}
}

// A long End is cut; C1 controls (U+009B is a CSI) go too.
func TestAttachEndIsCutAndClean(t *testing.T) {
	sr, sw := io.Pipe()
	go func() {
		_ = wire.WriteFrame(sw, wire.HelloFrame(wire.HelloBody{Machine: "attic\u009b2J", Agent: "k3f9a2"}))
		_ = wire.WriteFrame(sw, wire.EndFrame("a\u009b2J"+strings.Repeat("x", 4096)))
	}()
	why, hello := viewStream(sr, io.Discard, strings.NewReader(""), &bytes.Buffer{}, rule.View, make(chan [2]int))
	if len(why) > rule.MaxWords || strings.ContainsRune(why, 0x9b) || !strings.HasPrefix(why, "a2Jxx") || hello.Machine != "attic2J" {
		t.Errorf("why=%q (%d bytes) machine=%q", why, len(why), hello.Machine)
	}
}

// The service's refusal can carry the other machine's words: printed clean.
func TestAttachRefusalIsClean(t *testing.T) {
	c, s := net.Pipe()
	go func() {
		buf := make([]byte, 4096)
		_, _ = s.Read(buf)
		body := `{"error":"no\u001b]52;c;aGk=\u0007 way"}`
		_, _ = io.WriteString(s, "HTTP/1.1 403 Forbidden\r\nContent-Type: application/json\r\nContent-Length: "+strconv.Itoa(len(body))+"\r\n\r\n"+body)
	}()
	_, err := upgradeAttach(c, "k3f9a2@a", rule.Type, 80, 24)
	r, ok := err.(*attachRefused)
	if !ok || r.code != http.StatusForbidden || r.msg != "no]52;c;aGk= way" {
		t.Fatalf("%#v", err)
	}
}
