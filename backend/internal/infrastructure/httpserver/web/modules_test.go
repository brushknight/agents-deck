package web_test

import (
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/app/listeners"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/web"
)

// importRe: a static import or re-export, with or without names, in either
// quote style, over several lines: import x from './a.js', import { a,
// b } from "./a.js", import './a.js', export * from './a.js'.
var importRe = regexp.MustCompile(`(?m)^\s*(?:import|export)\b(?:[^;'"]*?\bfrom)?\s*['"]([^'"]+)['"]`)

// dynamicImportRe: import(...), which no guard can follow. The scripts import
// statically only.
var dynamicImportRe = regexp.MustCompile(`\bimport\s*\(`)

// commentRe: line comments (after a space or at a line's start) and block
// comments, which the guards don't read.
var commentRe = regexp.MustCompile(`/\*(?s:.*?)\*/|(?m:(?:^|[ \t])//.*$)`)

// source: a script without its comments.
func source(t *testing.T, name string) string {
	t.Helper()
	b, err := fs.ReadFile(web.Static(), name)
	if err != nil {
		t.Fatal(err)
	}
	return commentRe.ReplaceAllString(string(b), "")
}

// imports: the files a script imports, as paths in the static folder.
func imports(t *testing.T, name string) []string {
	t.Helper()
	src := source(t, name)
	var out []string
	for _, m := range importRe.FindAllStringSubmatch(src, -1) {
		if !strings.HasPrefix(m[1], "./") && !strings.HasPrefix(m[1], "../") {
			t.Errorf("%s imports %q: imports are relative, with their .js", name, m[1])
			continue
		}
		out = append(out, path.Join(path.Dir(name), m[1]))
	}
	if dynamicImportRe.MatchString(src) {
		t.Errorf("%s uses import(): imports are static, so the layer guard can read them", name)
	}
	return out
}

// The dashboard's scripts are native ES modules in folders (docs/frontend.md):
// every import names a file that is there, and the dashboard serves each one
// as JavaScript, the stylesheets as CSS, under the same strict CSP as the
// page. A module served as anything else is refused by the browser
// (X-Content-Type-Options: nosniff).
func TestModulesServed(t *testing.T) {
	s := &server.Server{Store: store.New(nil, "test", "0"), Static: web.Static(), WebSessions: httpserver.SessionsWith("x", "k"), LocalAddr: "127.0.0.1:7340"}
	h := (&listeners.Handlers{Server: s}).LocalHandler()
	const csp = "default-src 'none'; script-src 'self'; style-src 'self'"
	for _, name := range scripts(t) {
		w := get(t, h, "/"+name)
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") {
			t.Errorf("/%s: %d %q", name, w.Code, w.Header().Get("Content-Type"))
		}
		if !strings.HasPrefix(w.Header().Get("Content-Security-Policy"), csp) || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("/%s: CSP %q, nosniff %q", name, w.Header().Get("Content-Security-Policy"), w.Header().Get("X-Content-Type-Options"))
		}
		for _, dep := range imports(t, name) {
			if _, err := fs.Stat(web.Static(), dep); err != nil {
				t.Errorf("%s imports %s, which isn't there", name, dep)
			}
		}
	}
	html, _ := fs.ReadFile(web.Static(), "settings.html")
	sheets := regexp.MustCompile(`<link rel="stylesheet" href="\./([^"]+)">`).FindAllStringSubmatch(string(html), -1)
	if len(sheets) < 2 {
		t.Fatalf("settings.html links %d stylesheets", len(sheets))
	}
	for _, m := range sheets {
		if w := get(t, h, "/"+m[1]); w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/css") {
			t.Errorf("/%s: %d %q", m[1], w.Code, w.Header().Get("Content-Type"))
		}
	}
	// A component's stylesheet beside it is linked by the page: the CSP
	// allows no style element, so nothing else would load it.
	_ = fs.WalkDir(web.Static(), ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && strings.Contains(p, "/") && strings.HasSuffix(p, ".css") && !strings.Contains(string(html), `href="./`+p+`"`) {
			t.Errorf("%s isn't linked from settings.html", p)
		}
		return err
	})
}

// The layer folders and what each may import (docs/frontend.md, the layer
// table). "art" is the pixel art: the critter, hats, pets and their poses.
var mayImport = map[string][]string{
	"tokens":    {},
	"art":       {"art", "tokens"},
	"data":      {"data"},
	"rules":     {"rules", "tokens"},
	"atoms":     {"atoms", "rules", "art", "tokens"},
	"molecules": {"molecules", "atoms", "rules", "art", "tokens"},
	"organisms": {"organisms", "molecules", "atoms", "rules", "art", "tokens"},
	"templates": {"templates", "organisms", "molecules", "atoms", "rules", "art", "tokens"},
	"pages":     {"pages", "templates", "organisms", "molecules", "atoms", "rules", "art", "tokens", "data"},
}

// layerOf: a file's layer folder, or "" when it is in none.
func layerOf(p string) (layer string, folder bool) {
	dir, _, ok := strings.Cut(p, "/")
	if ok {
		if _, known := mayImport[dir]; known {
			return dir, true
		}
	}
	return "", false
}

// webAllowlist: layers_allowlist.txt, the known breaks of the rules, as a
// set of entries. It only shrinks.
func webAllowlist(t *testing.T) map[string]bool {
	t.Helper()
	b, err := os.ReadFile("layers_allowlist.txt")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, line := range strings.Split(string(b), "\n") {
		line, _, _ = strings.Cut(line, "#")
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			out[line] = true
		}
	}
	return out
}

// browserAdapter is main.js, the one script outside the layer folders: the
// page starts there, and it alone talks to the browser beyond the document
// (docs/frontend.md). It imports pages/ only; pages/app.js wires the rest.
const browserAdapter = "main.js"

var (
	// The browser beyond the document: its globals, the address and its
	// history, storage and cookies, the clipboard and the user agent, the
	// window's size, pixel ratio and media queries, and the page-wide key and
	// visibility listeners. No layer touches them; main.js passes down what a
	// page needs.
	browserRe = regexp.MustCompile(`(?m)(?:^|[^.\w$])(?:window\s*[.\[]|globalThis\b|localStorage\b|sessionStorage\b|indexedDB\b|location\s*[.\[=]|history\s*\.|navigator\s*\.|matchMedia\s*\(|devicePixelRatio\b|innerWidth\b|innerHeight\b)|\bdocument\s*\.\s*cookie\b|\bdocument\s*\.\s*visibilityState\b|\bdocument\s*\.\s*addEventListener\s*\(\s*['"](?:keydown|keyup|keypress|visibilitychange)['"]`)
	// The network. Only data/ talks to the service: data/client.js holds
	// the one fetch, data/events.js the event streams.
	networkRe = regexp.MustCompile(`\bfetch\s*\(|\bXMLHttpRequest\b|\bWebSocket\b|\bEventSource\b|\bsendBeacon\b`)
	fetchRe   = regexp.MustCompile(`\bfetch\s*\(`)
	streamRe  = regexp.MustCompile(`\bEventSource\b`)
	pascalRe  = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*\.js$`)
)

// The layers (docs/frontend.md): each layer folder imports only what the
// layer table lets it, statically, with either quote style; nothing imports
// main.js, the browser adapter, and main.js imports pages/ only. No layered
// file touches the browser beyond the document (window, globalThis, storage,
// cookies, location, history, navigator, the page-wide key listeners); only
// data/ talks to the network, anywhere in static/; rules/ and data/ draw
// nothing. Any other file outside the layer folders would need a line on
// layers_allowlist.txt, which is empty and only shrinks.
func TestLayers(t *testing.T) {
	allow := webAllowlist(t)
	used := map[string]bool{}
	n := 0
	for _, name := range scripts(t) {
		src := source(t, name)
		from, folder := layerOf(name)
		deps := imports(t, name)
		if fetchRe.MatchString(src) && name != "data/client.js" {
			t.Errorf("%s calls fetch: data/client.js is the one HTTP client", name)
		} else if streamRe.MatchString(src) && name != "data/events.js" {
			t.Errorf("%s opens an EventSource: data/events.js holds the event streams", name)
		} else if m := networkRe.FindString(src); m != "" && from != "data" {
			t.Errorf("%s uses %s: only data/ talks to the service", name, m)
		}
		if name == browserAdapter {
			for _, dep := range deps {
				if to, _ := layerOf(dep); to != "pages" {
					t.Errorf("%s imports %s: the browser adapter imports pages/ only (pages/app.js wires the rest)", name, dep)
				}
			}
			continue
		}
		if !folder {
			if entry := name + " has no layer"; allow[entry] {
				used[entry] = true
			} else {
				t.Errorf("%s is in no layer folder (docs/frontend.md): move it into one", name)
			}
			continue
		}
		n++
		for _, dep := range deps {
			to, _ := layerOf(dep)
			if !slices.Contains(mayImport[from], to) {
				if to == "" {
					to = "no layer"
				}
				t.Errorf("%s (%s) imports %s (%s): the layer table doesn't allow it", name, from, dep, to)
			}
		}
		if m := browserRe.FindString(src); m != "" {
			t.Errorf("%s uses %s: only %s talks to the browser", name, strings.TrimSpace(m), browserAdapter)
		}
		if (from == "rules" || from == "data") && regexp.MustCompile(`\bdocument\b`).MatchString(src) {
			t.Errorf("%s touches the document: %s draws nothing", name, from)
		}
		// A component is a PascalCase file that exports its function;
		// molecules and up are components only (atoms may hold helpers).
		base := path.Base(name)
		if pascalRe.MatchString(base) && !strings.Contains(src, "export function "+strings.TrimSuffix(base, ".js")+"(") {
			t.Errorf("%s doesn't export the function %s", name, strings.TrimSuffix(base, ".js"))
		}
		if !pascalRe.MatchString(base) && (from == "molecules" || from == "organisms" || from == "templates") {
			t.Errorf("%s: a %s file is a component, named after it in PascalCase", name, from)
		}
	}
	for entry := range allow {
		if strings.HasSuffix(entry, " has no layer") && !used[entry] {
			t.Errorf("layers_allowlist.txt: %q is no longer needed: delete the line", entry)
		} else if !strings.HasSuffix(entry, " has no layer") && !strings.HasSuffix(entry, " uses innerHTML") {
			t.Errorf("layers_allowlist.txt: %q isn't an entry this test knows", entry)
		}
	}
	if n < 10 {
		t.Errorf("only %d layered files found", n)
	}
	if len(allow) != 0 {
		t.Errorf("layers_allowlist.txt has %d entries: every script is in a layer folder now, and the list stays empty", len(allow))
	}
	// settings.js is gone: the page starts at main.js, the browser adapter,
	// and pages/app.js wires the pages.
	if _, err := fs.Stat(web.Static(), "settings.js"); err == nil {
		t.Error("settings.js is back: the page starts at main.js, and its parts are in the layers")
	}
	html, _ := fs.ReadFile(web.Static(), "settings.html")
	if got := regexp.MustCompile(`<script[^>]*src="([^"]+)"`).FindAllStringSubmatch(string(html), -1); len(got) != 1 || got[0][1] != "./"+browserAdapter {
		t.Errorf("settings.html loads %v: it loads ./%s alone", got, browserAdapter)
	}
	// What settings.js was: main.js and pages/app.js. The lists below keep
	// what moved out of it from coming back there.
	main, _ := fs.ReadFile(web.Static(), browserAdapter)
	app, _ := fs.ReadFile(web.Static(), "pages/app.js")
	js := append(append(append([]byte{}, main...), '\n'), app...)
	// One agent details: the page and the sidebar draw it with the organism.
	for name, want := range map[string]int{browserAdapter: 0, "pages/app.js": 0, "pages/AgentPage.js": 1, "templates/AgentSidebar.js": 1} {
		if c := strings.Count(source(t, name), "AgentDetails("); c != want {
			t.Errorf("%s calls AgentDetails %d times, want %d (the page and the sidebar once each)", name, c, want)
		}
	}
	for _, gone := range []string{"function buildAgent", "function buildBar", "function queueBlock", "function agentHead", "function barNumbers"} {
		if strings.Contains(string(js), gone) {
			t.Errorf("main.js or pages/app.js has %s: the agent details are organisms/AgentDetails.js", gone)
		}
	}
	// One shell: the menu, the frame, the toasts, "session ended" and the
	// routes are in templates/ and pages/router.js; the page drives them.
	for gone, owner := range map[string]string{
		"function parseHash": "pages/router.js", "const DRAW": "pages/router.js (router.add)", "const NAV": "pages/router.js (router.add)",
		"function badge": "templates/Sidebar.js", ".nav a": "templates/Sidebar.js", "#fold": "templates/Sidebar.js", "#foot": "templates/Sidebar.js",
		"#topbar": "templates/PageFrame.js", "#banner": "templates/PageFrame.js", "#config-banner": "templates/PageFrame.js", ".page > section": "templates/PageFrame.js",
		"toastTimer": "templates/Toasts.js", "#expired p": "templates/SessionEnded.js",
	} {
		if strings.Contains(string(js), gone) {
			t.Errorf("main.js or pages/app.js has %s: the shell's part is %s", gone, owner)
		}
	}
	// One Home: the deck, its tiles, pages, side column and Panel view are
	// pages/HomePage.js and its organisms; the page hands it the browser.
	for gone, owner := range map[string]string{
		"function drawHome": "pages/HomePage.js", "function fillDeck": "pages/HomePage.js", "function drawPanel": "pages/HomePage.js",
		"function drawEmptyDeck": "pages/HomePage.js", "function goPage": "pages/HomePage.js", "homePref": "pages/HomePage.js",
		"function tileIn": "organisms/AgentTile.js", "function cells": "organisms/DeckGrid.js", "function freeSpot": "organisms/DeckGrid.js",
		"function reconcile": "organisms/DeckGrid.js", "function fillGroups": "organisms/ProjectGroups.js", "function pageArrows": "organisms/PageBars.js",
		"function qrow": "molecules/NeedsYouRow.js", "function rrow": "molecules/ReadyRow.js", "function readyRows": "pages/HomePage.js",
		"function usageSec": "organisms/UsageCorner.js", "function summaryStrip": "organisms/SummaryStrip.js", "function panelHead": "organisms/PanelHead.js",
		"function needsYouSpots": "rules/deckPages.js", "function projectGroups": "rules/projectGroups.js", "function petFloor": "atoms/AgentFace.js",
		"function miniDeck": "organisms/MiniDeck.js", "function fitPanel": "templates/PanelLayout.js", "TOOL_COLORS": "art/colors.js",
	} {
		if strings.Contains(string(js), gone) {
			t.Errorf("main.js or pages/app.js has %s: Home's part is %s", gone, owner)
		}
	}
	// General, Updates, Troubleshoot and About are pages/, drawn from their
	// building blocks; pages/app.js passes their props and registers them.
	for gone, owner := range map[string]string{
		"function drawGeneral": "pages/GeneralPage.js", "function drawUpdates": "pages/UpdatesPage.js",
		"function drawTroubleshoot": "pages/TroubleshootPage.js", "function drawAbout": "pages/AboutPage.js",
		"function notesLines": "rules/updates.js", "const appUpdate": "rules/updates.js", "function boardOf": "rules/boards.js",
		"const WORDS": "rules/formats.js (say)", "function critter": "atoms/sprite.js", "function hatCells": "atoms/sprite.js",
		"function toggle": "atoms/Switch.js", "function seg": "molecules/ChoiceGroup.js", "function radioKeys": "molecules/ChoiceGroup.js",
		"function row(": "molecules/SettingRow.js", "function sec(": "molecules/Section.js", "function head(": "atoms/PageHead.js",
		"function jobLine": "molecules/JobProgress.js", "OTA_WORDS": "molecules/JobProgress.js", "function screen(": "atoms/BoardScreen.js",
		"const PETS_SWITCH": "pages/GeneralPage.js", "body.replaceChildren(frag)": "atoms/dom.js (swap)",
	} {
		if strings.Contains(string(js), gone) {
			t.Errorf("main.js or pages/app.js has %s: it is %s now", gone, owner)
		}
	}
	// Agents, Start an agent, Telegram and Network are pages/ too, with
	// what they share with the rest of the page in the layers below.
	for gone, owner := range map[string]string{
		"function drawAgents": "pages/AgentsPage.js", "function drawStart": "pages/StartPage.js",
		"function drawTelegram": "pages/TelegramPage.js", "function drawNetwork": "pages/NetworkPage.js",
		"function toolChip": "pages/AgentsPage.js", "function projectForm": "pages/AgentsPage.js", "function projectsSection": "pages/AgentsPage.js",
		"function projectDay": "pages/AgentsPage.js", "function loadToday": "pages/AgentsPage.js", "S.projForm": "pages/AgentsPage.js",
		"function mcpSection": "organisms/McpAccess.js", "const MCP_SCOPES": "organisms/McpAccess.js", "function cmdBlock": "organisms/McpAccess.js",
		"function cpuSection": "organisms/CpuGuard.js", "function usingTheMost": "organisms/CpuGuard.js", "function scheduleRows": "organisms/CpuGuard.js",
		"function weekPreview": "organisms/CpuGuard.js", "function cpuUserRow": "organisms/CpuGuard.js", "S.sched": "organisms/CpuGuard.js",
		"function bluetoothNetwork": "pages/NetworkPage.js", "function phones": "pages/NetworkPage.js", "S.pairing": "pages/NetworkPage.js",
		"function tgNewSec": "pages/TelegramPage.js", "function tgPickView": "pages/TelegramPage.js", "function tgChatRow": "pages/TelegramPage.js",
		"function tgStates": "pages/TelegramPage.js", "function tgAsk": "pages/TelegramPage.js", "function tgChatsSec": "pages/TelegramPage.js",
		"function tgUntil": "rules/telegram.js", "const tgChatName =": "rules/telegram.js", "const tgBot =": "rules/telegram.js",
		"const tgDat =": "atoms/tgParts.js", "const tgActs =": "atoms/tgParts.js", "'tgmenu-list'": "molecules/MenuButton.js",
		"function projectFace": "atoms/sprite.js", "const SCOPES": "rules/scopes.js", "const VIA =": "rules/links.js",
		"function linkStates": "rules/links.js", "class: 'ldots', role: 'list'": "molecules/LinkDots.js", "const dot =": "atoms/icon.js",
		"`pw-${d.id}`": "molecules/WifiForm.js", "'blk pad err'": "molecules/ErrorBox.js", "class: `note ": "atoms/Note.js",
		"h('select'": "atoms/Select.js", "const hhmm": "rules/time.js", "const pct = (n)": "rules/formats.js", "const sameFolder": "rules/projects.js",
		"icon('copy'": "atoms/CopyButton.js",
	} {
		if strings.Contains(string(js), gone) {
			t.Errorf("main.js or pages/app.js has %s: it is %s now", gone, owner)
		}
	}
	// The map is pages/MapPage.js on its layers: the organism, its legend
	// and tooltip, the router and the geometry as rules, the colours as art.
	for gone, owner := range map[string]string{
		"from './map.js'": "pages/MapPage.js", "function mapTile": "pages/MapPage.js", "function loadMap": "pages/MapPage.js",
		"function drawMap": "pages/MapPage.js", "mapTileEls": "pages/MapPage.js", "dimDrawing": "atoms/halfTint.js",
		"queries.deckMap": "pages/MapPage.js", "/v1/map/positions": "data/commands.js (mapPositions)", "/v1/links/": "data/commands.js (linkAdd, linkRemove)",
	} {
		if strings.Contains(string(js), gone) {
			t.Errorf("main.js or pages/app.js has %s: it is %s now", gone, owner)
		}
	}
	if !strings.Contains(string(js), "router.add('map', mapPage.route);") {
		t.Error("pages/app.js doesn't register the map with the router as pages/MapPage.js")
	}
	for _, gone := range []string{"map.js", "map-router.js"} {
		if _, err := fs.Stat(web.Static(), gone); err == nil {
			t.Errorf("%s is back: the map is pages/MapPage.js, organisms/AgentMap.js and its layers", gone)
		}
	}
	for _, page := range []string{"general", "updates", "troubleshoot", "about", "agents", "start", "telegram", "network"} {
		name := strings.ToUpper(page[:1]) + page[1:] + "Page"
		if !regexp.MustCompile(`router\.add\('` + page + `', \{ body: '` + page + `-body', view: ` + page + `Page, props: ` + page + `Props,`).Match(js) {
			t.Errorf("pages/app.js doesn't register %s with the router as pages/%s.js", page, name)
		}
	}
	// The Boards pages (the list and its tabs, a board's page, setting up a
	// new board, a flash in progress) are pages/ too, drawn from their own
	// components; pages/boardActions.js keeps what their buttons do.
	for gone, owner := range map[string]string{
		"function drawBoards": "pages/BoardsPage.js", "function boardTabs": "pages/BoardsPage.js", "function waitingCard": "pages/BoardsPage.js",
		"function newPortCard": "pages/BoardsPage.js", "function boardCard": "molecules/BoardCard.js", "function drawMagic": "organisms/MagicTrick.js",
		"function drawBoard(": "pages/BoardPage.js", "function connectionTiles": "pages/BoardPage.js", "function lanes": "pages/BoardPage.js",
		"function lane(": "pages/BoardPage.js", "function firmwareLine": "pages/BoardPage.js", "function renameLine": "pages/BoardPage.js",
		"function magicLine": "pages/BoardPage.js", "function labelled": "pages/BoardPage.js", "const UPLINKS": "pages/BoardPage.js",
		"function drawNewBoard": "pages/NewBoardPage.js", "function boardCards": "pages/NewBoardPage.js",
		"function drawFlash": "pages/FlashPage.js", "function otaSteps": "pages/FlashPage.js", "function progressBlock": "pages/FlashPage.js",
		"function timeLeft": "pages/FlashPage.js", "const FLASH_STEPS": "pages/FlashPage.js", "function stepsAt": "molecules/SetupSteps.js",
		"function filePanel": "molecules/FirmwareFile.js", "function fileButton": "molecules/FileButton.js", "function bootHelp": "molecules/BootHelp.js",
		"function addFlow": "molecules/BluetoothAddFlow.js", "const ADD_STEPS": "molecules/BluetoothAddFlow.js", "function nearbyRow": "molecules/NearbyBoard.js",
		"function signal(": "molecules/NearbyBoard.js", "function rcard": "molecules/Card.js", "function errorBox": "molecules/ErrorBox.js",
		"function connChip": "atoms/ConnChip.js", "const VIA =": "rules/links.js", "function linkStates": "rules/links.js", "const SCOPES = [": "rules/scopes.js",
		"function portWords": "rules/boards.js", "const hasUpdate": "rules/boards.js", "function fwText": "rules/firmware.js",
		"function nbOffers": "rules/firmware.js (firmwareOffers)", "function newerVersion": "rules/firmware.js", "function deviceFileTarget": "rules/firmware.js",
		"function portFileTarget": "rules/firmware.js", "const CORNERS": "rules/magic.js", "function roleOf": "rules/magic.js", "function setRole": "rules/magic.js (withRole)",
		"const mb =": "rules/formats.js",
	} {
		if strings.Contains(string(js), gone) {
			t.Errorf("main.js or pages/app.js has %s: it is %s now", gone, owner)
		}
	}
	// The agent's page, the agent sidebar and the pet view are pages/,
	// templates/ and organisms/ too; main.js keeps the address.
	for gone, owner := range map[string]string{
		"function drawAgent": "pages/AgentPage.js", "function fillAgent": "pages/AgentPage.js", "function updateAgent": "pages/AgentPage.js",
		"function agentCmd": "pages/AgentPage.js", "const detailsProps": "pages/AgentPage.js", "function queueOf": "pages/AgentPage.js",
		"const sending = new Map": "pages/AgentPage.js", "let agentView": "pages/AgentPage.js", "function tgHere": "pages/AgentPage.js",
		"const tgPaired": "pages/AgentPage.js", "const tgMenuBtn": "pages/AgentPage.js", "agentView.details.answer": "pages/AgentPage.js (key)",
		"function barEl": "templates/AgentSidebar.js", "let bar =": "templates/AgentSidebar.js", "let pendingPet": "templates/AgentSidebar.js",
		"function openPet": "templates/AgentSidebar.js", "const petOpen": "templates/AgentSidebar.js", "b.details = AgentDetails": "templates/AgentSidebar.js",
		"function fillPet": "organisms/PetView.js", "const barFill": "organisms/PetView.js", "'pvhearts'": "atoms/Hearts.js",
		"function seeHatch": "pages/hatching.js", "const HATCH_MS": "pages/hatching.js", "const bornUntil": "pages/hatching.js",
	} {
		if strings.Contains(string(js), gone) {
			t.Errorf("main.js or pages/app.js has %s: it is %s now", gone, owner)
		}
	}
	if !strings.Contains(string(js), "router.add('agent', agentPage.route);") {
		t.Errorf("pages/app.js doesn't register the agent's page with the router as pages/AgentPage.js (agentPage.route)")
	}
	for page, view := range map[string]string{"boards": "boardsPage, props: boardsProps", "board": "boardPage, props: boardProps", "newboard": "newBoardPage, props: newBoardProps", "flash": "flashPage, props: flashProps"} {
		if !regexp.MustCompile(`router\.add\('` + page + `', \{\s*body: '(` + page + `|newboard)-body', view: ` + view + `,`).Match(js) {
			t.Errorf("pages/app.js doesn't register %s with the router as a page component (view: %s)", page, view)
		}
	}
	// The rest of settings.js went to its layer too: the shell's reads,
	// counts and bar (pages/shell.js), the CPU banner, the Boards commands,
	// Telegram's Home cards and menu closers, and opening and drawing a page
	// (the router's Navigator). What talks to the browser is main.js alone.
	for gone, owner := range map[string]string{
		"async function load(": "pages/shell.js", "function showSystem": "pages/shell.js", "function drawTop": "pages/shell.js",
		"function setConn": "pages/shell.js", "function showConfigProblem": "pages/shell.js", "toasts.update": "pages/shell.js",
		"class: 'ask cpuask'": "organisms/CpuBanner.js", "function limitSays": "rules/cpu.js", "function cpuSecond": "rules/cpu.js",
		"const minutesSince": "rules/cpu.js", "async function deviceAction": "pages/boardActions.js", "async function uploadFile": "pages/boardActions.js",
		"async function btAddFor": "pages/boardActions.js", "async function nbIdentify": "pages/boardActions.js", "async function retryFlash": "pages/boardActions.js",
		"const btProps": "pages/boardActions.js", "class: 'ask tgneed'": "organisms/TelegramNeedCard.js", "'Link to an agent'": "organisms/TelegramHeldCard.js",
		"function tgNeeds(": "rules/telegram.js (tgNeedsOf)", "const tgNeedCount =": "rules/telegram.js (tgNeedCountOf)", "'.tgmenu .tgmenu-list'": "molecules/MenuButton.js (menuClosers)",
		"function firstError": "pages/router.js (Navigator)", "router.needs(page).some(": "pages/router.js (Navigator draw)", "parseHash(": "pages/router.js (Navigator route)",
		"busyUI": "pages/router.js (Navigator refresh)",
	} {
		if strings.Contains(string(js), gone) {
			t.Errorf("main.js or pages/app.js has %s: it is %s now", gone, owner)
		}
	}
	if regexp.MustCompile(`\brouter\.add\(|\bS\.\w`).Match(main) {
		t.Error("main.js registers pages or reads the page's state: it hands pages/app.js the browser, and pages/app.js wires the pages")
	}
}
