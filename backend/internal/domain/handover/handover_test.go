package handover

import (
	"strings"
	"testing"
)

const sid = "0b6c5e7a-1f2d-4c3b-9a8e-7d6c5b4a3f21"

func good() Manifest {
	h := strings.Repeat("a", 64)
	return Manifest{SessionID: sid, Files: []File{{Path: "", Size: 10, SHA256: h}, {Path: sid + "/subagents/x.jsonl", Size: 1, SHA256: h}},
		Work: Work{Branch: "feature/x", Commit: strings.Repeat("b", 40), Upstream: "origin/feature/x"}}
}

// What another machine sends is checked before anything is written.
func TestCheck(t *testing.T) {
	if err := Check(good()); err != nil {
		t.Fatal(err)
	}
	h := strings.Repeat("a", 64)
	for name, change := range map[string]func(*Manifest){
		"bad session":      func(m *Manifest) { m.SessionID = "../x" },
		"no transcript":    func(m *Manifest) { m.Files = m.Files[1:] },
		"two transcripts":  func(m *Manifest) { m.Files = append(m.Files, File{Path: "", SHA256: h}) },
		"dotdot":           func(m *Manifest) { m.Files[1].Path = sid + "/../../.credentials.json" },
		"absolute":         func(m *Manifest) { m.Files[1].Path = "/etc/passwd" },
		"other session":    func(m *Manifest) { m.Files[1].Path = "other-session-1234/x" },
		"session dir only": func(m *Manifest) { m.Files[1].Path = sid },
		"backslash":        func(m *Manifest) { m.Files[1].Path = sid + `\..\x` },
		"control":          func(m *Manifest) { m.Files[1].Path = sid + "/a\x1b[2Jb" },
		"bad hash":         func(m *Manifest) { m.Files[1].SHA256 = "zz" },
		"negative":         func(m *Manifest) { m.Files[1].Size = -1 },
		"too big":          func(m *Manifest) { m.Files[1].Size = MaxBytes },
		"too many": func(m *Manifest) {
			for i := 0; i <= MaxFiles; i++ {
				m.Files = append(m.Files, File{Path: sid + "/f" + strings.Repeat("x", i%50) + string(rune('a'+i%26)) + "-" + strings.Repeat("y", i/26), SHA256: h})
			}
		},
		"branch option": func(m *Manifest) { m.Work.Branch = "--upload-pack=x" },
		"branch dotdot": func(m *Manifest) { m.Work.Branch = "a..b" },
		"commit":        func(m *Manifest) { m.Work.Commit = "HEAD~1" },
	} {
		m := good()
		m.Files = append([]File(nil), m.Files...)
		change(&m)
		if Check(m) == nil {
			t.Errorf("%s passed", name)
		}
	}
}

func TestProjectDir(t *testing.T) {
	if got := ProjectDir("/work/shop.api"); got != "-work-shop-api" {
		t.Errorf("%q", got)
	}
}
