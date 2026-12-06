package model

import (
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/brushknight/agents-deck/backend/internal/paths"
)

// TelegramPrefix starts every prompt the Telegram bridge delivers.
const TelegramPrefix = "[Telegram] "

// PromptFileNames is a prompt as the deck keeps and shows it (lastPrompt): a
// Telegram prompt names its files by absolute path so the agent can open
// them, but every screen gets only their names ("image: 02-photo.jpg"), with
// no home folder or user name. Any other prompt is left as it is.
//
// It takes out the exact folder the bridge saves into,
// <data>/telegram/<bridge>/inbox/<chat>/<date>/<batch>/, so call it on the whole
// prompt, before it is cut to a length or joined into one line: a cut inside
// that folder would no longer match it.
func PromptFileNames(s string) string {
	if !strings.HasPrefix(strings.TrimLeft(s, " \t\r\n"), TelegramPrefix) {
		return s
	}
	root := filepath.Join(paths.Data(), "telegram")
	if !strings.Contains(s, root) {
		return s
	}
	return inboxDir(root).ReplaceAllString(s, "")
}

var (
	inboxMu   sync.Mutex
	inboxRoot string
	inboxRe   *regexp.Regexp
)

// inboxDir matches a batch folder under root, separator included:
// root/<bridge>/inbox/<chat>/<yyyy-mm-dd>/<batch>/ (a group's chat id is
// negative; inboxes from before chats have no chat folder). The bridge's own
// names never hold spaces or separators; root may.
func inboxDir(root string) *regexp.Regexp {
	inboxMu.Lock()
	defer inboxMu.Unlock()
	if inboxRe == nil || inboxRoot != root {
		const sep, name = `[/\\]`, `[^/\\\s]+`
		inboxRe = regexp.MustCompile(regexp.QuoteMeta(root) + sep + `[a-z0-9][a-z0-9-]*` + sep + `inbox` + sep +
			`(?:-?\d+` + sep + `)?\d{4}-\d{2}-\d{2}` + sep + name + sep)
		inboxRoot = root
	}
	return inboxRe
}
