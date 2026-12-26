package web_test

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/web"
)

// Settings shows the config.json problem line: the page has the banner,
// every load of the system and settings answers (pages/shell.js) hands the
// line to the page frame (templates/PageFrame.js), and it goes in as text,
// never as markup.
func TestConfigBannerShown(t *testing.T) {
	html, _ := fs.ReadFile(web.Static(), "settings.html")
	js, _ := fs.ReadFile(web.Static(), "pages/shell.js")
	if !strings.Contains(string(html), `id="config-banner"`) {
		t.Error("settings.html has no #config-banner")
	}
	load := regexp.MustCompile(`(?s)async function load\(what\) \{.*?\n  \}`).Find(js)
	if !regexp.MustCompile(`if \(what === 'system' \|\| what === 'settings'\) showConfigProblem\(r\?\.configProblem\)`).Match(load) {
		t.Errorf("load() doesn't hand configProblem to the banner:\n%s", load)
	}
	show := regexp.MustCompile(`(?s)function showConfigProblem\(text\) \{.*?\n  \}`).Find(js)
	if !strings.Contains(string(show), "frame.update({ config: text })") {
		t.Errorf("showConfigProblem doesn't hand the line to the frame:\n%s", show)
	}
	frame, _ := fs.ReadFile(web.Static(), "templates/PageFrame.js")
	if !strings.Contains(string(frame), "$('#config-banner')") || !strings.Contains(string(frame), "config.textContent = props.config || ''") || strings.Contains(string(frame), "innerHTML") {
		t.Errorf("templates/PageFrame.js doesn't write the config.json problem as text into #config-banner")
	}
}
