package handover

import (
	"strings"
	"testing"
)

const sid = "0b6c5e7a-1f2d-4c3b-9a8e-7d6c5b4a3f21"

func good() Manifest {
	return Manifest{SessionID: sid, Files: 2, Bytes: 11, Archive: Archive{Size: 300, SHA256: strings.Repeat("c", 64)},
		Work: Work{Branch: "feature/x", Commit: strings.Repeat("b", 40), Upstream: "origin/feature/x"}}
}

func goodList() []File {
	h := strings.Repeat("a", 64)
	return []File{{Path: "", Size: 10, SHA256: h}, {Path: sid + "/subagents/x.jsonl", Size: 1, SHA256: h}}
}

// What another machine sends is checked before anything is written.
func TestCheck(t *testing.T) {
	if err := Check(good()); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Manifest){
		"bad session":     func(m *Manifest) { m.SessionID = "../x" },
		"no files":        func(m *Manifest) { m.Files = 0 },
		"negative":        func(m *Manifest) { m.Bytes = -1 },
		"too big":         func(m *Manifest) { m.Bytes = MaxBytes + 1 },
		"too many":        func(m *Manifest) { m.Files = MaxFiles + 1 },
		"no archive":      func(m *Manifest) { m.Archive.Size = 0 },
		"archive too big": func(m *Manifest) { m.Archive.Size = ArchiveCap(m.Files, m.Bytes) + 1 },
		"archive of nothing": func(m *Manifest) {
			m.Files, m.Bytes, m.Archive.Size = 1, 0, 1<<30
		},
		"archive hash":  func(m *Manifest) { m.Archive.SHA256 = "zz" },
		"branch option": func(m *Manifest) { m.Work.Branch = "--upload-pack=x" },
		"branch dotdot": func(m *Manifest) { m.Work.Branch = "a..b" },
		"commit":        func(m *Manifest) { m.Work.Commit = "HEAD~1" },
	} {
		m := good()
		change(&m)
		if Check(m) == nil {
			t.Errorf("%s passed", name)
		}
	}
}

// The file list in the archive is checked against the manifest.
func TestCheckList(t *testing.T) {
	if err := CheckList(good(), goodList()); err != nil {
		t.Fatal(err)
	}
	h := strings.Repeat("a", 64)
	for name, change := range map[string]func(*[]File){
		"no transcript":    func(l *[]File) { *l = (*l)[1:] },
		"two transcripts":  func(l *[]File) { (*l)[1].Path = "" },
		"dotdot":           func(l *[]File) { (*l)[1].Path = sid + "/../../.credentials.json" },
		"absolute":         func(l *[]File) { (*l)[1].Path = "/etc/passwd" },
		"other session":    func(l *[]File) { (*l)[1].Path = "other-session-1234/x" },
		"session dir only": func(l *[]File) { (*l)[1].Path = sid },
		"backslash":        func(l *[]File) { (*l)[1].Path = sid + `\..\x` },
		"control":          func(l *[]File) { (*l)[1].Path = sid + "/a\x1b[2Jb" },
		"bad hash":         func(l *[]File) { (*l)[1].SHA256 = "zz" },
		"negative":         func(l *[]File) { (*l)[1].Size = -1 },
		"more bytes":       func(l *[]File) { (*l)[1].Size = 2 },
		"fewer bytes":      func(l *[]File) { (*l)[1].Size = 0 },
		"more files":       func(l *[]File) { *l = append(*l, File{Path: sid + "/y", SHA256: h}) },
	} {
		l := goodList()
		change(&l)
		if CheckList(good(), l) == nil {
			t.Errorf("%s passed", name)
		}
	}
}

// A conversation over the caps is refused with its real size and the
// caps; one the disk here can't take with both numbers.
func TestFitsAndRoom(t *testing.T) {
	if Fits(MaxFiles, MaxBytes) != nil || Room(10<<20, 10<<20+Spare) != nil {
		t.Fatal("refused at the caps")
	}
	err := Fits(1191, 5<<30+300<<20)
	if err == nil || !strings.Contains(err.Error(), "5.3 GB in 1191 files") || !strings.Contains(err.Error(), "at most 4 GB and 20000 files") {
		t.Errorf("too big: %v", err)
	}
	if err := Fits(MaxFiles+1, 1); err == nil {
		t.Error("too many files passed")
	}
	err = Room(526<<20, 900<<20)
	if err == nil || !strings.Contains(err.Error(), "needs 1.5 GB (526 MB for the conversation and its archive, and 1 GB to spare)") ||
		!strings.Contains(err.Error(), "900 MB is free") {
		t.Errorf("no room: %v", err)
	}
	if PackRoom(100<<20, 1<<30+100<<20) != nil {
		t.Error("pack refused at the line")
	}
	err = PackRoom(5<<30, 6<<30-1)
	if err == nil || !strings.Contains(err.Error(), "needs 6 GB (about 5 GB packed, and 1 GB to spare)") || !strings.Contains(err.Error(), "6 GB is free") {
		t.Errorf("no room to pack: %v", err)
	}
	if Needs(100, 20) != 120 || Needs(100, 0) != 200 {
		t.Error("Needs")
	}
}

func TestSize(t *testing.T) {
	for n, want := range map[int64]string{12: "12 bytes", 512 << 10: "512 KB", 749 << 20: "749 MB", 114<<20 + 300<<10: "114 MB", 3 << 29: "1.5 GB"} {
		if got := Size(n); got != want {
			t.Errorf("Size(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestProjectDir(t *testing.T) {
	if got := ProjectDir("/work/shop.api"); got != "-work-shop-api" {
		t.Errorf("%q", got)
	}
}
