package web_test

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/web"
)

// Settings shows the config.json problem line: the page has the banner,
// every load of the system and settings answers hands the line to it, and
// it goes in as text, never as markup.
func TestConfigBannerShown(t *testing.T) {
	html, _ := fs.ReadFile(web.Static(), "settings.html")
	js, _ := fs.ReadFile(web.Static(), "settings.js")
	if !strings.Contains(string(html), `id="config-banner"`) {
		t.Error("settings.html has no #config-banner")
	}
	load := regexp.MustCompile(`(?s)async function load\(what\) \{.*?\n\}`).Find(js)
	if !regexp.MustCompile(`if \(what === 'system' \|\| what === 'settings'\) showConfigProblem\(r\?\.configProblem\)`).Match(load) {
		t.Errorf("load() doesn't hand configProblem to the banner:\n%s", load)
	}
	show := regexp.MustCompile(`(?s)function showConfigProblem\(text\) \{.*?\n\}`).Find(js)
	if !strings.Contains(string(show), "b.textContent = text") || strings.Contains(string(show), "innerHTML") {
		t.Errorf("showConfigProblem:\n%s", show)
	}
}
