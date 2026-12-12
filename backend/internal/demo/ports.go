package demo

import "github.com/brushknight/agents-deck/backend/internal/application/ports/controller"

// The ports the demo implements for the transports.
var (
	_ controller.Controller = (*Demo)(nil)
	_ controller.Prompter   = (*Demo)(nil)
	_ controller.Typer      = (*Demo)(nil)
	_ controller.Restarter  = (*Demo)(nil)
	_ controller.Restorer   = (*Demo)(nil)
)
