package admin

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/server"
)

// Start here: while a machine of the workspace is out of reach, one of its
// agents can be started afresh on this machine, in the same folder on the
// same branch, with its last prompt. Only when that folder is here and is on
// that branch: nothing switches branches or makes folders.

// hereCheck says whether folder is a folder here, on branch (any branch when
// branch is empty), and why not.
type hereCheck struct {
	OK     bool   `json:"ok"`
	Folder bool   `json:"folder"`           // the folder is here
	Branch string `json:"branch,omitempty"` // the branch it is on here
	Why    string `json:"why,omitempty"`
}

func checkHere(folder, branch string) hereCheck {
	folder = strings.TrimSpace(folder)
	if folder == "" || !filepath.IsAbs(folder) {
		return hereCheck{Why: "no folder to start in"}
	}
	if fi, err := os.Stat(folder); err != nil || !fi.IsDir() {
		return hereCheck{Why: "there's no " + folder + " on this machine"}
	}
	c := hereCheck{Folder: true}
	if branch == "" {
		c.OK = true
		return c
	}
	out, err := exec.Command("git", "-C", folder, "branch", "--show-current").Output()
	c.Branch = strings.TrimSpace(string(out))
	switch {
	case err != nil:
		c.Why = folder + " isn't a git folder here, so it can't be on " + branch
	case c.Branch != branch:
		on := c.Branch
		if on == "" {
			on = "no branch"
		}
		c.Why = "here " + folder + " is on " + on + ", not " + branch
	default:
		c.OK = true
	}
	return c
}

// GET /admin/v1/start-here?folder=&branch=: can an agent start here.
func (a *Admin) startHereCheck(w http.ResponseWriter, r *http.Request) {
	c := checkHere(r.URL.Query().Get("folder"), r.URL.Query().Get("branch"))
	if c.OK && a.Starter == nil {
		c.OK, c.Why = false, "this service can't start agents (demo mode)"
	}
	writeJSON(w, http.StatusOK, c)
}

// StartHere is an agent to start afresh on this machine.
type StartHere struct {
	Folder string `json:"folder"`
	Branch string `json:"branch"` // the folder must be on it
	Prompt string `json:"prompt"` // its first task: the other agent's last prompt
	Title  string `json:"title"`
	Tool   string `json:"tool"`
}

// POST /admin/v1/start-here: checks again, then starts it and sends the
// prompt once it is ready.
func (a *Admin) startHere(w http.ResponseWriter, r *http.Request) {
	var b StartHere
	if err := readBody(r, 16<<10, &b); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if a.Starter == nil {
		writeErr(w, http.StatusServiceUnavailable, "this service can't start agents (demo mode)")
		return
	}
	if c := checkHere(b.Folder, b.Branch); !c.OK {
		writeErr(w, http.StatusConflict, c.Why)
		return
	}
	tool := b.Tool
	if tool == "" {
		tool = "claude"
	}
	if !oneOf(tool, ProjectTools...) {
		writeErr(w, http.StatusBadRequest, "tool must be one of "+strings.Join(ProjectTools, ", "))
		return
	}
	prompt := ""
	if strings.TrimSpace(b.Prompt) != "" {
		var err error
		if prompt, err = server.CleanPrompt(b.Prompt); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	id, err := a.Starter.Create(server.CreateOpts{Dir: filepath.Clean(b.Folder), Title: strings.TrimSpace(b.Title), Tool: tool})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if prompt != "" {
		go a.firstPrompt(ProjectStarted{ID: id, Project: "start here", Folder: b.Folder, Tool: tool, Prompt: prompt})
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"id": id, "folder": filepath.Clean(b.Folder), "tool": tool, "prompted": prompt != ""})
}
