package device

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/paircode"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/tokenchange"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/tokencreate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/mcpget"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// The Settings page's MCP tokens and pairing codes (the management API).
// Each needs admin and is marked Local. A token's secret and a pairing code
// are credentials: they go in the answer that makes them and nowhere else,
// so a refusal never words them, and the audit line (the listener's, or the
// bus's) has the call and its status only. A refusal is an
// apperrors.Refusal with the status the API has always answered.

// Page is what the page's calls need beyond Deps: where MCP clients and
// new devices connect.
type Page struct {
	// MCPURL is where MCP clients connect over HTTP
	// (http://127.0.0.1:<port>/mcp); Agentctl starts the stdio transport.
	MCPURL, Agentctl string
	// PairInfo is where a new device connects: the network listener's URL
	// and the CA fingerprint ("" when the listener is off). nil: off.
	PairInfo func() (url, ca string)
}

// RegisterPage puts the page's MCP and pairing calls on b, over the
// service and the page svc gives when a call runs (the fields it is built
// from can change until the service is up).
func RegisterPage(b *bus.Bus, svc func() (*Service, Page)) {
	p := page{svc}
	bus.Register(b, p.mcp)
	bus.Register(b, p.createToken)
	bus.Register(b, p.changeToken)
	bus.Register(b, p.pairCode)
}

type page struct{ svc func() (*Service, Page) }

// The body limit the API has always kept for these calls.
const maxPageBody = 4096

var errNoMCP = apperrors.Refuse(503, "MCP is not available on this service")

// MCPInfo is the MCP section: the tokens (never their secrets) and where
// MCP clients connect.
type MCPInfo struct {
	Agentctl string          `json:"agentctl"`
	Tokens   []devices.Token `json:"tokens"`
	URL      string          `json:"url"`
}

func (p page) mcp(_ context.Context, _ mcpget.MCPGetQuery) (MCPInfo, error) {
	s, pg := p.svc()
	if s.d.Tokens == nil {
		return MCPInfo{}, errNoMCP
	}
	return MCPInfo{Tokens: s.d.Tokens.List(), URL: pg.MCPURL, Agentctl: pg.Agentctl}, nil
}

// TokenMade is a new token, shown this once, with the commands that add it
// to Claude Code.
type TokenMade struct {
	Commands map[string]string `json:"commands"`
	Name     string            `json:"name"`
	Scope    access.Scope      `json:"scope"`
	Token    string            `json:"token"`
	URL      string            `json:"url"`
}

func (p page) createToken(_ context.Context, c tokencreate.TokenCreateCommand) (TokenMade, error) {
	s, pg := p.svc()
	if s.d.Tokens == nil {
		return TokenMade{}, errNoMCP
	}
	var b struct {
		Name  string `json:"name"`
		Scope string `json:"scope"`
	}
	if err := readBody(c.Body, &b); err != nil {
		return TokenMade{}, err
	}
	if b.Scope == "" {
		b.Scope = string(access.Act)
	}
	sc, err := access.ParseScope(b.Scope)
	if err != nil {
		return TokenMade{}, apperrors.Refuse(400, err.Error())
	}
	secret, t, err := s.CreateToken(b.Name, sc)
	if err != nil {
		return TokenMade{}, apperrors.Refuse(400, err.Error())
	}
	return TokenMade{Token: secret, Name: t.Name, Scope: t.Scope, URL: pg.MCPURL,
		Commands: MCPCommands(pg.MCPURL, pg.Agentctl, secret)}, nil
}

// MCPCommands are the `claude mcp add` lines for a token: over HTTP with
// the Authorization header, and over stdio (agentctl mcp) with the token in
// AGENTSDECK_MCP_TOKEN.
func MCPCommands(url, agentctl, token string) map[string]string {
	if strings.ContainsAny(agentctl, " '\"") {
		agentctl = "'" + strings.ReplaceAll(agentctl, "'", `'\''`) + "'"
	}
	return map[string]string{
		"http":  "claude mcp add --transport http agents-deck " + url + " --header \"Authorization: Bearer " + token + "\"",
		"stdio": "claude mcp add agents-deck -e AGENTSDECK_MCP_TOKEN=" + token + " -- " + agentctl + " mcp",
	}
}

func (p page) changeToken(_ context.Context, c tokenchange.TokenChangeCommand) (struct{}, error) {
	s, _ := p.svc()
	if s.d.Tokens == nil {
		return struct{}{}, errNoMCP
	}
	var err error
	switch c.Do {
	case "revoke":
		err = s.RevokeToken(c.Token, c.Caller.String())
	case "remove":
		err = s.RemoveToken(c.Token)
	default:
		return struct{}{}, apperrors.Refuse(404, "unknown action: revoke or remove")
	}
	if errors.Is(err, devices.ErrUnknown) {
		return struct{}{}, apperrors.Refuse(404, "no such token")
	}
	return struct{}{}, err
}

// PairCode is a one-time code for a device, where it connects, and until
// when the code is good.
type PairCode struct {
	CA      string `json:"ca"`
	Code    string `json:"code"`
	Expires string `json:"expires"`
	Name    string `json:"name"`
	Scope   string `json:"scope"`
	URL     string `json:"url"`
}

// pairCode makes a code a phone or panel trades for its own certificate on
// the network listener: view unless the body asks for more.
func (p page) pairCode(_ context.Context, c paircode.PairCodeCommand) (PairCode, error) {
	s, pg := p.svc()
	var b struct {
		Name  string `json:"name"`
		Scope string `json:"scope"`
	}
	if err := readBody(c.Body, &b); err != nil {
		return PairCode{}, err
	}
	if b.Scope == "" {
		b.Scope = string(access.View)
	}
	sc, err := access.ParseScope(b.Scope)
	if err == nil {
		err = devices.ValidName(b.Name)
	}
	if err != nil {
		return PairCode{}, apperrors.Refuse(400, err.Error())
	}
	url, ca := "", ""
	if pg.PairInfo != nil {
		url, ca = pg.PairInfo()
	}
	if url == "" || s.d.Devices == nil {
		return PairCode{}, apperrors.Refuse(409, "devices can't connect over the network: turn on Let paired devices connect over the network, then restart the service")
	}
	code, expires, err := s.Code(b.Name, sc)
	if err != nil {
		return PairCode{}, apperrors.Refuse(400, err.Error())
	}
	return PairCode{Name: b.Name, Scope: string(sc), Code: code, URL: url, CA: ca,
		Expires: expires.UTC().Format(time.RFC3339)}, nil
}

// readBody decodes an optional JSON body of at most maxPageBody bytes
// (empty is fine); what can't be read is a 400.
func readBody(body io.Reader, v any) error {
	if body == nil {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(body, maxPageBody))
	if err != nil {
		return apperrors.Refuse(400, err.Error())
	}
	if len(b) == 0 {
		return nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return apperrors.Refuse(400, "the body is not valid JSON")
	}
	return nil
}
