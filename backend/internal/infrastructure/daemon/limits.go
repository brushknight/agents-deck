package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"time"

	limitsrule "github.com/brushknight/agents-deck/backend/internal/domain/limits"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/accounts"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/codex"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/limits"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
)

// Usage limits, from what Claude Code and Codex report themselves (see
// package limits): the status line command, limit hits in Claude
// transcripts, and Codex rollouts.

func (d *Daemon) startLimits() {
	d.limits = &limits.Book{}
	d.limitsKeep = &limits.Keeper{Book: d.limits, Path: paths.Limits()}
	if err := d.limitsKeep.Load(); err != nil {
		log.Printf("limits: %v", err)
	}
	claude.LimitHit = d.limitHit
}

// LimitsState is every account's limits, named as the deck names accounts:
// the deck's state reads it (serve hands it to readmodel/deck).
func (d *Daemon) LimitsState() []model.Limits {
	if d.limits == nil {
		return nil
	}
	inUse := accounts.InUse()
	return d.limits.State(func(tool, place string) string {
		if tool != "claude" || !inUse {
			return ""
		}
		for _, a := range accounts.List() {
			if a.Path() == place {
				return a.Name
			}
		}
		return ""
	})
}

// claudePlace is the config folder of a Claude account: CLAUDE_CONFIG_DIR,
// or ~/.claude when it is unset.
func claudePlace(dir string) string {
	if dir == "" {
		return accounts.Home()
	}
	return filepath.Clean(dir)
}

// StatusLine takes one status line report (agentctl statusline): the
// account's config folder and Claude Code's status line input.
func (d *Daemon) StatusLine(dir string, body []byte) error {
	var sl limitsrule.StatusLine
	if err := json.Unmarshal(body, &sl); err != nil {
		return err
	}
	if d.limits != nil && d.limits.Claude(claudePlace(dir), sl, time.Now()) {
		d.Store.Touch()
	}
	return nil
}

// limitHit is claude.LimitHit: a transcript recorded a limit hit. It runs
// while the store is locked, so the redraw is asked for on the side.
func (d *Daemon) limitHit(transcript, text string, at time.Time) {
	h, ok := limitsrule.ParseHit(text, at)
	if !ok || d.limits == nil {
		return
	}
	place := ""
	if a, ok := accounts.ForTranscript(transcript); ok {
		place = a.Path()
	} else { // <config folder>/projects/<project>/<session>.jsonl
		place = filepath.Dir(filepath.Dir(filepath.Dir(transcript)))
	}
	if d.limits.Hit("claude", place, h, at) {
		go d.Store.Touch()
	}
}

// WatchLimits saves the limits to limits.json when they changed, reads Codex's newest rollout for its rate limits, and redraws
// when a window passes its reset, every 15 seconds.
func (d *Daemon) WatchLimits(ctx context.Context) {
	if d.limits == nil {
		return
	}
	var seenPath string
	var seenMod time.Time
	last := ""
	for {
		if d.Cfg.Codex == nil || *d.Cfg.Codex {
			home := codex.Home()
			if f, mod := codex.Newest(filepath.Join(home, "sessions"), 8, time.Now()); f != "" && (f != seenPath || !mod.Equal(seenMod)) {
				seenPath, seenMod = f, mod
				for _, r := range codex.RateLimits(f) {
					d.limits.Codex(home, r.Limits, r.At)
				}
			}
		}
		if d.limitsKeep != nil {
			if err := d.limitsKeep.Save(); err != nil {
				log.Printf("limits: saving: %v", err)
			}
		}
		b, _ := json.Marshal(d.LimitsState())
		if s := string(b); s != last {
			last = s
			d.Store.Touch()
		}
		if !wait(ctx, 15*time.Second) {
			return
		}
	}
}

// UsageEverySession is "Report usage from every Claude session": with on,
// the deck's status line goes into every Claude account's own settings.json
// (Claude Code's default folder too), so sessions started outside the deck
// report their usage as well; with off, the status lines they had come back.
func (d *Daemon) UsageEverySession(on bool) error {
	dirs := usageDirs(paths.Separate(), os.Getenv("CLAUDE_CONFIG_DIR"), accounts.Home(), accounts.List())
	var errs []error
	for _, dir := range dirs {
		var err error
		if on {
			err = claude.AddDeckStatusLine(dir, d.Agentctl, paths.StatusLineSaved())
		} else {
			err = claude.RemoveDeckStatusLine(dir, paths.StatusLineSaved())
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// usageDirs are the Claude config folders "Report usage from every Claude
// session" writes to: Claude Code's default folder (home, ~/.claude), the
// service's own CLAUDE_CONFIG_DIR when it has one, and every account's. A
// deck with a data folder of its own (a test deck, see paths.Separate) writes
// only the folders of the accounts in its own config.json: never ~/.claude
// (also through a symlink), and never an inherited CLAUDE_CONFIG_DIR, which
// is a real account's folder when the test deck was started from the pane of
// an agent the real deck runs in another account.
func usageDirs(separate bool, configDir, home string, list []accounts.Account) []string {
	home = resolved(home)
	var dirs []string
	seen := map[string]bool{}
	add := func(dir string) {
		if dir == "" {
			return
		}
		dir = filepath.Clean(dir)
		real := resolved(dir)
		if seen[real] || (separate && real == home) {
			return
		}
		seen[real] = true
		dirs = append(dirs, dir)
	}
	add(home)
	if !separate {
		add(configDir)
	}
	for _, a := range list {
		add(a.Path())
	}
	return dirs
}

// resolved is dir clean, with its symlinks followed where it exists.
func resolved(dir string) string {
	dir = filepath.Clean(dir)
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		return r
	}
	return dir
}
