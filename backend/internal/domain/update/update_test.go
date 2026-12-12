package update

import (
	"strings"
	"testing"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		candidate, current string
		want               bool
	}{
		{"0.2.0", "0.1.0", true},
		{"0.1.0", "0.2.0", false},
		{"0.2.0", "0.2.0", false},
		{"0.2.1", "0.2.0", true},
		{"1.0.0", "0.9.9", true},
		{"0.10.0", "0.9.0", true}, // numbers, not strings
		{"0.2.0", "0.2.0-rc.1", true},
		{"0.2.0-rc.1", "0.2.0", false},
		{"0.2.0-rc.2", "0.2.0-rc.1", true},
		{"0.2.0-rc.11", "0.2.0-rc.2", true},
		{"0.2.0-beta", "0.2.0-alpha.1", true},
		{"0.2.0-alpha.1", "0.2.0-alpha", true},
		{"0.2.0+build.9", "0.2.0", false}, // build metadata doesn't count
		{"v0.3.0", "0.2.0", true},
		{"0.3.0", "dev", false}, // a build from source is never older
		{"dev", "0.2.0", false},
		{"", "0.2.0", false},
		{"0.3", "0.2.0", false},
	}
	for _, c := range cases {
		if got := Newer(c.candidate, c.current); got != c.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", c.candidate, c.current, got, c.want)
		}
	}
}

func TestOfferFor(t *testing.T) {
	const page = "https://releases.example/tag/v0.3.0"
	base := Release{Kind: KindArchive, Current: "0.2.0", Latest: "0.3.0", Signed: true, Page: page}
	with := func(f func(*Release)) Release { r := base; f(&r); return r }
	cases := []struct {
		name    string
		r       Release
		state   string
		self    bool
		message string // a part of it; "" means none
	}{
		{"self-updating", base, StateAvailable, true, ""},
		{"up to date", with(func(r *Release) { r.Latest = "0.2.0" }), StateNone, false, ""},
		{"from source", with(func(r *Release) { r.Kind = KindSource }), StateDisabled, false, "development build"},
		{"from source, no key", with(func(r *Release) { r.Kind, r.Signed = KindSource, false }), StateDisabled, false, "development build"},
		{"no key, newer", with(func(r *Release) { r.Signed = false }), StateDisabled, false, "Version 0.3.0 is out: download it from " + page},
		{"no key, same", with(func(r *Release) { r.Signed, r.Latest = false, "0.2.0" }), StateDisabled, false, "no release key"},
		{"deb", with(func(r *Release) { r.Kind = KindDeb }), StateAvailable, false, "sudo apt install"},
		{"zip", with(func(r *Release) { r.Kind = KindZip }), StateAvailable, false, "unzipped by hand"},
		{"beside the app", with(func(r *Release) { r.Exe, r.MacApp = "/opt/demo/agentctl", "/Applications/agents deck.app" }), StateAvailable, false, "separate copy (/opt/demo/agentctl)"},
		{"deb, nothing newer", with(func(r *Release) { r.Kind, r.Latest = KindDeb, "0.1.0" }), StateNone, false, ""},
	}
	for _, c := range cases {
		o := OfferFor(c.r)
		if o.State != c.state || o.SelfUpdate != c.self || (c.message == "") != (o.Message == "") || !strings.Contains(o.Message, c.message) {
			t.Errorf("%s: %+v", c.name, o)
		}
	}
}

func TestNotifyOnly(t *testing.T) {
	for kind, want := range map[string]bool{KindDeb: true, KindZip: true, KindApp: false, KindArchive: false, KindWindows: false, KindSource: false} {
		if NotifyOnly(kind) != want {
			t.Errorf("NotifyOnly(%q) = %v", kind, !want)
		}
	}
}
