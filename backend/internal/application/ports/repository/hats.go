package repository

import "github.com/brushknight/agents-deck/backend/internal/domain/hats"

// HatRepository keeps the hats set by hand, by folder (config.json "hats").
// The adapter is infrastructure/hats.Book.
type HatRepository interface {
	// Set stores a hat for folder (auto: removes the one set by hand),
	// after the rules in domain/hats check it.
	Set(folder, shape, color string, auto bool) error
	// Overrides is a copy of every hat set by hand, by clean folder.
	Overrides() map[string]hats.Override
}
