package redact

import "github.com/brushknight/agents-deck/backend/internal/domain/model"

// Prompt redacts a prompt's text in place (title, detail, context and the
// options' labels), as the store keeps it.
func Prompt(p *model.Prompt) {
	if p == nil {
		return
	}
	p.Title = String(p.Title)
	p.Detail = String(p.Detail)
	p.Context = String(p.Context)
	for i := range p.Options {
		p.Options[i].Label = String(p.Options[i].Label)
	}
}
