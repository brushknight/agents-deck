package records

import (
	"errors"
	"log"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
)

// Workspace settings: one register each in the collection "setting", the
// same on every machine. Settings that belong to one machine (its ports,
// boards, CPU guard, tokens) stay in its config.json.
const (
	// SettingOnAway: what the screens do when a machine is out of reach,
	// "ask" (the default) or "nothing".
	SettingOnAway = "onAway"
)

// OnAway values.
const (
	OnAwayAsk     = "ask"
	OnAwayNothing = "nothing"
)

// ErrOnAway: an onAway that is neither "ask" nor "nothing".
var ErrOnAway = errors.New(`onAway must be "ask" or "nothing"`)

// Settings are the workspace settings on the feed.
type Settings struct{ feed Feed }

// NewSettings is the workspace settings on f.
func NewSettings(f Feed) *Settings { return &Settings{feed: f} }

// OnAway is the workspace's onAway; "" when none was set on the feed.
func (s *Settings) OnAway() string {
	var v string
	if _, err := s.feed.Get(CollSettings, SettingOnAway, &v); err != nil {
		log.Printf("settings: reading the shared feed: %v", err)
		return ""
	}
	return v
}

// SetOnAway sets the workspace's onAway, on every machine.
func (s *Settings) SetOnAway(v string) error {
	if v != OnAwayAsk && v != OnAwayNothing {
		return ErrOnAway
	}
	return s.feed.Do(feed.PutOp(CollSettings, SettingOnAway, v))
}
