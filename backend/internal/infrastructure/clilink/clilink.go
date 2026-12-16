// Package clilink is the agentctl command for terminals: a link to this
// agentctl in my PATH folder (~/.local/bin), the adapter of
// ports/out/clilink. It never removes a file it didn't make.
package clilink

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/clilink"
)

// Link is the link Dir/agentctl to Exe. With no Dir or no Exe (and on
// Windows, where the installer puts agentctl in place) it can't change.
type Link struct {
	Dir string // where the link goes (~/.local/bin)
	Exe string // the agentctl it links to
}

var _ clilink.Link = Link{}

func (l Link) path() string {
	if l.Dir == "" || runtime.GOOS == "windows" {
		return ""
	}
	return filepath.Join(l.Dir, "agentctl")
}

// State: whether an agentctl is in PATH or at the link, and whether this
// service may change the link.
func (l Link) State() clilink.State {
	st := clilink.State{}
	link := l.path()
	if p, err := exec.LookPath("agentctl"); err == nil {
		st.Installed, st.Path = true, p
	}
	if link != "" && l.Exe != "" {
		if t, err := os.Readlink(link); err == nil {
			st.Installed, st.Path = true, link
			st.CanChange = t == l.Exe
		} else if _, err := os.Lstat(link); errors.Is(err, os.ErrNotExist) {
			st.CanChange = true
		}
	}
	return st
}

// Set adds the link (on) or takes it out. A link that is already as asked
// is fine.
func (l Link) Set(on bool) error {
	link := l.path()
	if link == "" || l.Exe == "" {
		return clilink.ErrNotHere
	}
	if on {
		if t, err := os.Readlink(link); err == nil && t == l.Exe {
			return nil
		}
		if _, err := os.Lstat(link); err == nil {
			return &clilink.InTheWay{Reason: link + " is already there and isn't this agentctl: remove it first"}
		}
		if err := os.MkdirAll(l.Dir, 0o755); err != nil {
			return err
		}
		return os.Symlink(l.Exe, link)
	}
	t, err := os.Readlink(link)
	if err != nil {
		return nil
	}
	if t != l.Exe {
		return &clilink.InTheWay{Reason: link + " points to another agentctl: it stays"}
	}
	return os.Remove(link)
}
