package main

import (
	"fmt"
	"io"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

// moveProgress is a move arriving here as the service says it
// (agentsvc.Progress).
type moveProgress struct {
	Agent, From, Step string
	Sent, Total       int64
}

// progressEvery is how often agentctl asks how far a move has got.
var progressEvery = 3 * time.Second

// watchHandover prints how far the move of agent has got, every few
// seconds, to w, until done gives the move's end.
func watchHandover(agent string, done <-chan error, w io.Writer) error {
	var last moveProgress
	lastAt := time.Now()
	for {
		select {
		case err := <-done:
			return err
		case <-time.After(progressEvery):
		}
		var out struct{ Moves []moveProgress }
		if callTimeout("GET", "/admin/v1/handovers", nil, &out, 10*time.Second) != nil {
			continue // an older service, or a busy one: the move goes on
		}
		for _, p := range out.Moves {
			if p.Agent != agent {
				continue
			}
			now := time.Now()
			if line := progressLine(last, p, now.Sub(lastAt)); line != "" {
				fmt.Fprintln(w, line)
			}
			last, lastAt = p, now
		}
	}
}

// progressLine is a line saying how far a move has got, from prev to p in
// took; "" when there is nothing new to say.
func progressLine(prev, p moveProgress, took time.Duration) string {
	switch p.Step {
	case "packing":
		if prev.Step == "packing" {
			return ""
		}
		return "  packing the conversation on " + shown(p.From)
	case "sending":
		if p.Total <= 0 {
			return "  received " + handover.Size(p.Sent)
		}
		line := fmt.Sprintf("  received %s of %s (%d%%)", handover.Size(p.Sent), handover.Size(p.Total), p.Sent*100/p.Total)
		if prev.Step == "sending" && p.Sent > prev.Sent && took > 0 {
			line += fmt.Sprintf(", %.1f MB/s", float64(p.Sent-prev.Sent)/(1<<20)/took.Seconds())
		}
		return line
	case "unpacking":
		if prev.Step == "unpacking" {
			return ""
		}
		return "  received all " + handover.Size(p.Total) + "; unpacking and checking it here"
	case "starting":
		if prev.Step == "starting" {
			return ""
		}
		return "  putting its folder on its branch and starting Claude here"
	}
	return ""
}
