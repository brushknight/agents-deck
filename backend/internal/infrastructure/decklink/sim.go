package decklink

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/decklink/linkpb"
)

// `agentctl link sim`: a simulated board on the daemon's socket. The
// command only reads flags and lines; the frames are built here.

// SimFields is the Subscribe field mask for a list of field groups
// ("tile,prompt").
func SimFields(s string) (uint32, error) {
	var f uint32
	for _, part := range strings.Split(s, ",") {
		switch strings.TrimSpace(part) {
		case "tile":
			f |= uint32(linkpb.FieldGroup_FIELDS_TILE)
		case "card":
			f |= uint32(linkpb.FieldGroup_FIELDS_CARD)
		case "prompt":
			f |= uint32(linkpb.FieldGroup_FIELDS_PROMPT)
		case "numbers":
			f |= uint32(linkpb.FieldGroup_FIELDS_NUMBERS)
		case "":
		default:
			return 0, fmt.Errorf("unknown field group %q (tile, card, prompt, numbers)", part)
		}
	}
	return f, nil
}

// NewSimBoard is the simulated board on rw: it says Hello as board id (type
// "sim", firmware fw), subscribes to fields, speaks JSON lines if asJSON,
// and prints every event it gets to out.
func NewSimBoard(rw io.ReadWriter, id, fw string, fields uint32, asJSON bool, out io.Writer) *Board {
	b := NewBoard(rw, &linkpb.Hello{Protocol: 1, BoardId: id, Type: "sim", Firmware: fw}, fields)
	if asJSON {
		b.Mode = JSON
	}
	b.Event = func(f *linkpb.Frame) {
		if line := Describe(f); line != "" {
			fmt.Fprintln(out, line)
		}
	}
	// A simulated board has no radio: it keeps the network and pretends it
	// joined (a documentation address), so `agentctl link wifi` can be tried.
	b.Wifi = func(w *linkpb.WifiConfig) (uint32, string) {
		st := &linkpb.NetStatus{Transport: linkpb.Transport_TRANSPORT_SERIAL, Wifi: linkpb.WifiState_WIFI_NOT_SET}
		if !w.Forget {
			st.Wifi, st.Ssid, st.Ip, st.Rssi = linkpb.WifiState_WIFI_IDLE, w.Ssid, "192.0.2.50", -50
		}
		go func() {
			time.Sleep(500 * time.Millisecond)
			b.Send(&linkpb.Frame{Body: &linkpb.Frame_NetStatus{NetStatus: st}})
		}()
		return 204, ""
	}
	return b
}

// SimCommand runs one line typed into `agentctl link sim` (its words w) on
// board b: state, hats, live, answer, focus, interrupt, dismiss, resume,
// move. quit is the caller's.
func SimCommand(b *Board, w []string) error {
	agent := func() (*linkpb.Agent, error) {
		if len(w) < 2 {
			return nil, fmt.Errorf("usage: %s <agent id or title>", w[0])
		}
		if a := b.Agent(w[1]); a != nil {
			return a, nil
		}
		return nil, fmt.Errorf("no agent %q on this board", w[1])
	}
	switch w[0] {
	case "state":
		b.Send(&linkpb.Frame{Body: &linkpb.Frame_GetState{GetState: &linkpb.GetState{}}})
	case "hats":
		b.Send(&linkpb.Frame{Body: &linkpb.Frame_ListHats{ListHats: &linkpb.ListHats{}}})
	case "live":
		b.Send(&linkpb.Frame{Body: &linkpb.Frame_ListLive{ListLive: &linkpb.ListLive{}}})
	case "answer":
		a, err := agent()
		if err != nil {
			return err
		}
		if a.Waiting == nil || len(w) < 3 {
			return errors.New("usage: answer <agent> <key> (the agent must be waiting; subscribe with --fields tile,prompt)")
		}
		b.Send(&linkpb.Frame{Body: &linkpb.Frame_Answer{Answer: &linkpb.Answer{AgentId: a.Id, PromptId: a.Waiting.Id, Key: w[2]}}})
	case "focus", "interrupt", "dismiss", "resume":
		a, err := agent()
		if err != nil {
			return err
		}
		frames := map[string]*linkpb.Frame{
			"focus":     {Body: &linkpb.Frame_Focus{Focus: &linkpb.Focus{AgentId: a.Id}}},
			"interrupt": {Body: &linkpb.Frame_Interrupt{Interrupt: &linkpb.Interrupt{AgentId: a.Id}}},
			"dismiss":   {Body: &linkpb.Frame_Dismiss{Dismiss: &linkpb.Dismiss{AgentId: a.Id}}},
			"resume":    {Body: &linkpb.Frame_Resume{Resume: &linkpb.Resume{AgentId: a.Id}}},
		}
		b.Send(frames[w[0]])
	case "move":
		a, err := agent()
		if err != nil {
			return err
		}
		if len(w) < 3 {
			return errors.New("usage: move <agent> <slot>")
		}
		n, err := strconv.Atoi(w[2])
		if err != nil {
			return err
		}
		b.Send(&linkpb.Frame{Body: &linkpb.Frame_Move{Move: &linkpb.Move{AgentId: a.Id, Slot: uint32(n)}}})
	default:
		return fmt.Errorf("unknown command %q", w[0])
	}
	return nil
}
