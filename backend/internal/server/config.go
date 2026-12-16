package server

import "github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"

// ConfigEdit is one edit of config.json, as agentctl sends it (POST
// /local/config, served by the HTTP adapter's /local routes).
type ConfigEdit = httpserver.ConfigEdit
