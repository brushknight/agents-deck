// Package project holds the project rules: a project is a piece of work
// you start agents in, one or more folders with what its agents start with
// (a tool, a Claude account and a hat, each optional). What a valid project
// is, which project a name means and that a folder belongs to one project
// are decided here. Where the list is kept is not this package's business
// (repository.ProjectRepository), and neither is what is on this computer:
// the rules ask a Machine.
package project

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/brushknight/agents-deck/backend/internal/domain/hats"
)

// Project is a piece of work you start agents in: one or more folders (an
// app, its web front end and its server, say), with what agents start with:
// a tool, a Claude account and a hat (each optional). Settings, Agents
// keeps the list; Home starts an agent in one of its folders.
type Project struct {
	// ID stays the same when the project is renamed or its folders change,
	// for links to it from elsewhere.
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Folders []string `json:"folders"`           // full paths ("~/" allowed, kept as written); agents start in the first by default
	Folder  string   `json:"folder"`            // the first of Folders (what older versions read and write)
	Tool    string   `json:"tool,omitempty"`    // claude | codex | shell ("" = claude)
	Account string   `json:"account,omitempty"` // a Claude account's name ("" = the default)
	Hat     *Hat     `json:"hat,omitempty"`     // nil: the folder's own hat
	// Tags are short words for the project (`ios`, `web`), the same on
	// every machine of a workspace.
	Tags []string `json:"tags,omitempty"`
	// Path and Paths are Folder and Folders in full (~/ expanded), in
	// answers only; never stored.
	Path  string   `json:"path,omitempty"`
	Paths []string `json:"paths,omitempty"`
	// Elsewhere is the project's folders on the other machines of a
	// workspace: Folders are this machine's. Kept by those machines;
	// answers only, a change here never touches them.
	Elsewhere []Folder `json:"elsewhere,omitempty"`
	// Aliases are other ids that mean this project: the ids of projects
	// with the same name, made on two machines, that became this one. In
	// answers only.
	Aliases []string `json:"aliases,omitempty"`
}

// Folder is a project folder on a named machine, as written there.
type Folder struct {
	Machine string `json:"machine"`
	Folder  string `json:"folder"`
}

// Hat is a project's hat: a shape and a colour from the deck's set.
type Hat struct {
	Shape string `json:"shape"`
	Color string `json:"color"`
}

// Tools are the tools a project can start.
var Tools = []string{"claude", "codex", "shell"}

// Max caps the list; a project's name is at most 40 characters and it has
// at most 20 folders on each machine, and 20 tags of at most 32
// characters.
const (
	Max        = 200
	maxName    = 40
	maxFolders = 20
	MaxTags    = 20
	maxTag     = 32
)

// The status each kind of refusal answers with on HTTP, as the audit log
// keeps them: wrong input, no such project, a clash with another project,
// and nothing here to start agents with.
const (
	CodeInvalid     = 400
	CodeMissing     = 404
	CodeClash       = 409
	CodeUnavailable = 503
)

// Error is a project change refused, with the status it answers with
// (CodeInvalid, CodeMissing, CodeClash or CodeUnavailable). Its text is
// the sentence every transport shows.
type Error struct {
	Code int
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

// Refuse is a refusal of kind code that reads msg.
func Refuse(code int, msg string) error { return &Error{Code: code, Msg: msg} }

// Missing is the refusal for a name or id that is no project.
func Missing(name string) error { return Refuse(CodeMissing, "no project called "+name) }

// Machine is what the rules ask of this computer: a folder in full, whether
// it is a folder here, and whether a Claude account has that name.
type Machine interface {
	// Expand turns a leading ~/ into the home folder.
	Expand(path string) string
	// IsDir: path is a folder on this computer.
	IsDir(path string) bool
	// HasAccount: a Claude account has this name.
	HasAccount(name string) bool
}

// CleanDir is a folder in full (~/ expanded), cleaned; "" when it isn't a
// full path.
func CleanDir(f string, m Machine) string {
	f = strings.TrimSpace(f)
	if f == "" {
		return ""
	}
	dir := filepath.Clean(m.Expand(f))
	if !filepath.IsAbs(dir) {
		return ""
	}
	return dir
}

// WithPaths fills in each project's full paths, for answers.
func WithPaths(list []Project, m Machine) []Project {
	for i := range list {
		list[i].Path = m.Expand(list[i].Folder)
		list[i].Paths = make([]string, len(list[i].Folders))
		for j, f := range list[i].Folders {
			list[i].Paths[j] = m.Expand(f)
		}
	}
	return list
}

// Clean checks a project and tidies it: names and folders are trimmed,
// empty and repeated folders dropped, an empty hat is none. A project with
// only Folder (from an older client) is a project with that one folder. A
// refusal is plain text: the caller says what kind it is.
func Clean(p Project, m Machine) (Project, error) {
	p.Name = strings.TrimSpace(p.Name)
	if len(p.Folders) == 0 && strings.TrimSpace(p.Folder) != "" {
		p.Folders = []string{p.Folder}
	}
	var folders []string
	seen := map[string]bool{}
	for _, f := range p.Folders {
		f = strings.TrimSpace(f)
		dir := filepath.Clean(m.Expand(f))
		if f == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		folders = append(folders, f)
	}
	p.Folders = folders
	switch {
	case p.Name == "":
		return p, errors.New("give the project a name")
	case utf8.RuneCountInString(p.Name) > maxName:
		return p, fmt.Errorf("a project's name is at most %d characters", maxName)
	case strings.ContainsAny(p.Name, "/\\\n\r\t"):
		return p, errors.New("a project's name can't have a slash or a line break")
	case len(p.Folders) == 0 && len(p.Elsewhere) == 0:
		return p, errors.New("give the project's folder")
	case len(p.Folders) > maxFolders:
		return p, fmt.Errorf("a project has at most %d folders", maxFolders)
	}
	for _, f := range p.Folders {
		dir := m.Expand(f)
		if !filepath.IsAbs(dir) {
			return p, fmt.Errorf("give the folder as a full path (or ~/…): %q", f)
		}
		if !m.IsDir(dir) {
			return p, fmt.Errorf("there is no folder %s on this computer", f)
		}
	}
	p.Folder = ""
	if len(p.Folders) > 0 {
		p.Folder = p.Folders[0]
	}
	tags, err := CleanTags(p.Tags)
	if err != nil {
		return p, err
	}
	p.Tags = tags
	if p.Tool != "" && !slices.Contains(Tools, p.Tool) {
		return p, fmt.Errorf("tool must be one of %s", strings.Join(Tools, ", "))
	}
	if p.Account != "" {
		if !m.HasAccount(p.Account) {
			return p, fmt.Errorf("no Claude account called %s", p.Account)
		}
		if p.Tool != "" && p.Tool != "claude" {
			return p, errors.New("an account is for Claude Code: pick claude as the tool, or no account")
		}
	}
	if p.Hat != nil && p.Hat.Shape == "" && p.Hat.Color == "" {
		p.Hat = nil
	}
	if p.Hat != nil {
		if err := hats.Validate(p.Hat.Shape, p.Hat.Color); err != nil {
			return p, err
		}
	}
	return p, nil
}

// CleanTags checks a project's tags and tidies them: trimmed, lower case,
// each once, in the order given. A tag is 1 to 32 letters (a to z), digits,
// dashes, dots or underscores.
func CleanTags(in []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, t := range in {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" || seen[t] {
			continue
		}
		if !ValidTag(t) {
			return nil, fmt.Errorf("a tag is 1 to %d letters, digits, dashes, dots or underscores: %q", maxTag, t)
		}
		seen[t] = true
		out = append(out, t)
	}
	if len(out) > MaxTags {
		return nil, fmt.Errorf("a project has at most %d tags", MaxTags)
	}
	return out, nil
}

// ValidTag: t is a tag as CleanTags keeps it.
func ValidTag(t string) bool {
	if t == "" || len(t) > maxTag {
		return false
	}
	for _, r := range t {
		ok := r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.' || r == '_'
		if !ok {
			return false
		}
	}
	return true
}

// Find finds a project by its name (without case), its id or one of its
// aliases; -1 for none.
func Find(list []Project, name string) int {
	for i, p := range list {
		if strings.EqualFold(p.Name, name) || (p.ID != "" && p.ID == name) {
			return i
		}
	}
	if name == "" {
		return -1
	}
	for i, p := range list {
		if slices.Contains(p.Aliases, name) {
			return i
		}
	}
	return -1
}

// FolderOwner is the project other than self (by id) that lists one of
// folders exactly, and that folder as written there; -1 for none.
func FolderOwner(list []Project, self string, folders []string, m Machine) (int, string) {
	for _, f := range folders {
		dir := CleanDir(f, m)
		for i, p := range list {
			if p.ID == self {
				continue
			}
			for _, g := range p.Folders {
				if CleanDir(g, m) == dir {
					return i, g
				}
			}
		}
	}
	return -1, ""
}

// Fits checks p, cleaned already, against the rest of the list, as the
// project at index self (-1 for a new one): its name is no other project's
// (without case, nor another's id), and none of its folders is another
// project's (a folder belongs to one project; one inside another project's
// folder is fine).
func Fits(list []Project, self int, p Project, m Machine) error {
	if j := Find(list, p.Name); j >= 0 && j != self {
		return Refuse(CodeClash, "there is a project called "+p.Name+" already")
	}
	id := ""
	if self >= 0 {
		id = list[self].ID
	}
	if i, f := FolderOwner(list, id, p.Folders, m); i >= 0 {
		return Refuse(CodeClash, f+" is a folder of "+list[i].Name+" already: a folder belongs to one project")
	}
	return nil
}
