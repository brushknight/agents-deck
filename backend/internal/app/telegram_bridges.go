package app

import (
	"context"
	"log"
	"os"
	"path/filepath"

	chatsvc "github.com/brushknight/agents-deck/backend/internal/application/services/chat"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/chat"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/telegram"
)

// newTelegram makes the Telegram bridges of the service (the app starts them).
// Their prompts go in like any other: the prompt command in queue mode,
// through the bus, from the caller "telegram" (scope act), so they wait for
// a busy agent and show in the audit log as POST /v1/agents/{id}/prompt.
func newTelegram(srv *server.Server, st *store.Store, keys pki.Keystore, demo bool, changed func()) *telegram.Service {
	chats := chatsvc.NewService(srv.Prompt)
	var base string
	if demo {
		base, _ = standInAPI()
	} else {
		base = liveAPI()
	}
	s := &telegram.Service{
		Keys:    keys,
		Path:    filepath.Join(paths.Data(), "telegram.json"),
		Dir:     filepath.Join(paths.Data(), "telegram"),
		Base:    base, // tests: a stand-in for the Bot API on this computer ("": Telegram's)
		Limit:   prompt.MaxBytes,
		Logf:    log.Printf,
		Changed: changed, // the dashboard's "telegram" event
		Deliver: func(agent, text string) (chat.Delivery, error) {
			return chats.Deliver(context.Background(), agent, text)
		},
		InQueue: func(agent, id string) (int, bool) {
			if srv.Queue == nil {
				return 0, false
			}
			for i, it := range srv.Queue.List(agent) {
				if it.ID == id {
					return i + 1, true
				}
			}
			return 0, false
		},
		Agent: func(id string) (chat.AgentInfo, bool) {
			e, ok := st.Get(id)
			if !ok {
				return chat.AgentInfo{}, false
			}
			title := e.A.Title
			if title == "" {
				title = e.A.AITitle
			}
			if title == "" {
				title = e.A.Folder
			}
			n := 0
			if srv.Queue != nil {
				n = srv.Queue.Count(id)
			}
			return chat.AgentInfo{Title: title, Status: string(e.A.Status), Queued: n, Ended: e.A.Status == model.Exited}, true
		},
	}
	return s
}

// standInAPI reads AGENTS_DECK_TELEGRAM_API, a stand-in for the Bot API in
// tests. Only an address on this computer counts (telegram.StandIn); any
// other value is ignored, and the log says so. set: a stand-in is in use.
func standInAPI() (base string, set bool) {
	v := os.Getenv("AGENTS_DECK_TELEGRAM_API")
	base, ok := telegram.StandIn(v)
	if !ok {
		log.Printf("telegram: AGENTS_DECK_TELEGRAM_API ignored: a stand-in Bot API must be on this computer (http://127.0.0.1:<port>)")
	}
	return base, base != ""
}

// liveAPI is the Bot API a real deck uses: always Telegram's. A real deck
// never takes AGENTS_DECK_TELEGRAM_API (it would hand a real bot token to
// whatever listens on that port); only a demo does. Set, it's ignored here
// with a warning.
func liveAPI() string {
	if os.Getenv("AGENTS_DECK_TELEGRAM_API") != "" {
		log.Printf("telegram: AGENTS_DECK_TELEGRAM_API ignored: only a demo (agentctl serve --demo) uses a stand-in Bot API")
	}
	return ""
}

// telegramInDemo: a demo runs the Telegram bridges only against a stand-in
// Bot API on this computer, for tests; without one it runs none.
func telegramInDemo() bool {
	_, set := standInAPI()
	return set
}
