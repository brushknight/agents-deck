package repository

import "github.com/brushknight/agents-deck/backend/internal/domain/project"

// ProjectRepository keeps the project list (projects.json in the data
// folder), in the order it was made. Projects kept by an older version are
// read with their folder as a list and an id, which is kept. The adapter is
// the management API's (admin/projects.go) for now; it also tells the
// screens when an agent's project changes.
type ProjectRepository interface {
	// List is the list as it is kept now.
	List() []project.Project
	// Edit changes the list under its lock: fn gets the list as it is
	// kept and returns the list to keep. An error from fn keeps the list
	// as it was and is Edit's answer; so is an error writing it.
	Edit(fn func(list []project.Project) ([]project.Project, error)) error
}
