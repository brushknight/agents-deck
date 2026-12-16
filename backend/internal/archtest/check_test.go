package archtest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The checker's own tests: it must catch what it claims to, on a made-up
// module and on made-up import graphs, never on a real package.

func TestLoadFindsViolations(t *testing.T) {
	pkgs, err := load("testdata/fake")
	if err != nil {
		t.Fatal(err)
	}
	got := check(pkgs, nil)
	want := []string{
		"internal/application/bus -> net/http: application never imports net/http",
		"internal/domain/agent -> internal/domain/agent/testdata/helper: imports a module package the test does not read",
		"internal/domain/agent -> internal/infrastructure/tmux: domain imports only domain, not infrastructure",
		"internal/domain/agent calls time.Now: domain takes the time from a clock",
		"internal/domain/prompt -> os: domain never imports os",
		"internal/domain/prompt calls time.Now: domain takes the time from a clock",
		"internal/infrastructure/tmux calls os.Rename: state files are replaced through filestore.Write",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d problems, want %d:\n%s", len(got), len(want), strings.Join(got, "\n"))
	}
	for i := range want {
		if !strings.HasPrefix(got[i], want[i]) {
			t.Errorf("problem %d:\n got %s\nwant %s...", i, got[i], want[i])
		}
	}
}

func TestCheck(t *testing.T) {
	tests := []struct {
		name  string
		pkgs  []pkg
		allow []string
		want  []string // a substring of each problem, in order; none means clean
	}{
		{
			name: "inward imports are fine",
			pkgs: []pkg{
				{path: "internal/domain/agent", imports: []string{"errors", "internal/domain/prompt"}},
				{path: "internal/domain/prompt"},
				{path: "internal/application/bus", imports: []string{"context", "internal/domain/agent"}},
				{path: "internal/infrastructure/tmux", imports: []string{"os/exec", "internal/application/bus", "internal/domain/agent"}},
				{path: "internal/app", imports: []string{"internal/infrastructure/tmux", "internal/infrastructure/httpserver"}},
				{path: "internal/infrastructure/httpserver", imports: []string{"net/http", "internal/infrastructure/tmux"}},
				{path: "cmd/agentctl", imports: []string{"internal/app"}},
			},
		},
		{
			name: "domain reaches out",
			pkgs: []pkg{
				{path: "internal/domain/agent", imports: []string{"internal/application/bus", "google.golang.org/protobuf/proto"}},
				{path: "internal/application/bus"},
			},
			want: []string{
				"internal/domain/agent -> google.golang.org/protobuf/proto: domain imports the standard library only",
				"internal/domain/agent -> internal/application/bus: domain imports only domain, not application",
			},
		},
		{
			name: "application reaches out",
			pkgs: []pkg{
				{path: "internal/application/services/agent", imports: []string{"os/exec", "internal/infrastructure/tmux"}, timeNow: true},
				{path: "internal/application/bus", timeNow: true}, // only services take a clock
				{path: "internal/infrastructure/tmux"},
			},
			want: []string{
				"internal/application/services/agent -> internal/infrastructure/tmux: application imports only domain and application",
				"internal/application/services/agent -> os/exec: application never imports os/exec",
				"internal/application/services/agent calls time.Now",
			},
		},
		{
			name: "one transport imports another, and app",
			pkgs: []pkg{
				{path: "internal/infrastructure/decklink", imports: []string{"internal/infrastructure/httpserver/handlers/agent", "internal/app"}},
				{path: "internal/infrastructure/httpserver/handlers/agent"},
				{path: "internal/app"},
			},
			want: []string{
				"internal/infrastructure/decklink -> internal/app: only cmd imports app",
				"internal/infrastructure/decklink -> internal/infrastructure/httpserver/handlers/agent: a transport",
			},
		},
		{
			name: "linkpb outside the Deck Link adapter",
			pkgs: []pkg{
				{path: "internal/infrastructure/decklink", imports: []string{"internal/infrastructure/decklink/linkpb"}},
				{path: "internal/infrastructure/decklink/linkpb"},
				{path: "internal/app", imports: []string{"internal/infrastructure/decklink/linkpb"}},
			},
			want: []string{"internal/app -> internal/infrastructure/decklink/linkpb: only the Deck Link adapter imports linkpb"},
		},
		{
			name: "a transport's own packages, and another's",
			pkgs: []pkg{
				{path: "internal/infrastructure/httpserver/server", imports: []string{"internal/infrastructure/httpserver/httpapi"}},
				{path: "internal/infrastructure/httpserver/httpapi"},
				{path: "internal/infrastructure/mcp", imports: []string{"internal/infrastructure/httpserver/httpapi"}},
				{path: "internal/infrastructure/decklink", imports: []string{"internal/infrastructure/decklink/linkpb"}},
				{path: "internal/infrastructure/decklink/linkpb"},
				{path: "internal/infrastructure/serial", imports: []string{"internal/infrastructure/decklink"}},
				{path: "cmd/agentctl", imports: []string{"internal/infrastructure/httpserver/server", "internal/infrastructure/decklink/linkpb"}},
			},
			want: []string{
				"cmd/agentctl -> internal/infrastructure/decklink/linkpb: only the Deck Link adapter imports linkpb",
				"internal/infrastructure/mcp -> internal/infrastructure/httpserver/httpapi: a transport (internal/infrastructure/httpserver)",
				"internal/infrastructure/serial -> internal/infrastructure/decklink: a transport (internal/infrastructure/decklink)",
			},
		},
		{
			name: "domain touches files, the network or the system",
			pkgs: []pkg{
				{path: "internal/domain/agent", imports: []string{"os", "net/netip", "syscall", "io/fs", "path/filepath"}},
				{path: "internal/domain/links", imports: []string{"os"}},
				{path: "internal/infrastructure/daemon", imports: []string{"os", "net", "syscall"}}, // infrastructure may
			},
			want: []string{
				"internal/domain/agent -> net/netip: domain never imports net/netip",
				"internal/domain/agent -> os: domain never imports os",
				"internal/domain/agent -> syscall: domain never imports syscall",
				"internal/domain/links -> os: domain never imports os",
			},
		},
		{
			name: "os.Rename outside filestore",
			pkgs: []pkg{
				{path: "internal/infrastructure/filestore", renames: true},
				{path: "internal/infrastructure/tmux", renames: true},
				{path: "internal/application/queue", renames: true},
			},
			want: []string{
				"internal/application/queue calls os.Rename",
				"internal/infrastructure/tmux calls os.Rename: state files are replaced through filestore.Write",
			},
		},
		{
			name:  "an os.Rename line no longer needed",
			allow: []string{"internal/oldqueue calls os.Rename"},
			want:  []string{`allowlist.txt:1: "internal/oldqueue calls os.Rename" is no longer needed: delete this line`},
		},
		{
			name: "a package with no layer",
			pkgs: []pkg{{path: "internal/newthing"}, {path: "internal/archtest"}},
			want: []string{"internal/newthing has no layer"},
		},
		{
			name: "cmd and the folders give every layer",
			pkgs: []pkg{
				{path: "cmd/agentctl", imports: []string{"os/exec", "internal/app", "internal/infrastructure/tmux"}},
				{path: "internal/app", imports: []string{"internal/infrastructure/httpserver"}},
				{path: "internal/infrastructure/tmux"},
				{path: "internal/infrastructure/httpserver"},
				{path: "internal/server"},
			},
			want: []string{"internal/server has no layer: move it into internal/{domain,application,infrastructure,app}"},
		},
		{
			name:  "an allowlist line no longer needed",
			pkgs:  []pkg{{path: "internal/infrastructure/tmux"}},
			allow: []string{"internal/daemon -> internal/infrastructure/tmux"},
			want:  []string{`allowlist.txt:1: "internal/daemon -> internal/infrastructure/tmux" is no longer needed: delete this line`},
		},
		{
			name: "the new folders get no allowlist",
			pkgs: []pkg{
				{path: "internal/domain/agent", imports: []string{"internal/infrastructure/tmux"}},
				{path: "internal/infrastructure/tmux"},
			},
			allow: []string{"internal/domain/agent -> internal/infrastructure/tmux"},
			want: []string{
				"allowlist.txt:1: \"internal/domain/agent -> internal/infrastructure/tmux\": packages in the new folders get no allowlist entries",
				"internal/domain/agent -> internal/infrastructure/tmux: domain imports only domain",
			},
		},
		{
			name:  "a bad or doubled line",
			pkgs:  []pkg{{path: "internal/infrastructure/tmux"}},
			allow: []string{"internal/daemon imports internal/infrastructure/tmux", "internal/daemon -> internal/infrastructure/tmux", "internal/daemon -> internal/infrastructure/tmux"},
			want: []string{
				"allowlist.txt:1: \"internal/daemon imports internal/infrastructure/tmux\" is not",
				"allowlist.txt:2: \"internal/daemon -> internal/infrastructure/tmux\" is no longer needed",
				"allowlist.txt:3: \"internal/daemon -> internal/infrastructure/tmux\" is listed twice",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var allow []entry
			for i, a := range tt.allow {
				allow = append(allow, entry{key: a, line: i + 1})
			}
			got := check(tt.pkgs, allow)
			if len(got) != len(tt.want) {
				t.Fatalf("got %d problems, want %d:\n%s", len(got), len(tt.want), strings.Join(got, "\n"))
			}
			for i, w := range tt.want {
				if !strings.Contains(got[i], w) {
					t.Errorf("problem %d:\n got %s\nwant it to contain %s", i, got[i], w)
				}
			}
		})
	}
}

// The real allowlist stays sorted, so lines are easy to find and delete.
func TestAllowlistIsSorted(t *testing.T) {
	allow, err := readAllowlist("allowlist.txt")
	if err != nil {
		t.Fatal(err)
	}
	keys := make([]string, len(allow))
	for i, e := range allow {
		keys[i] = e.key
	}
	if !slices.IsSorted(keys) {
		t.Error("allowlist.txt: keep the lines sorted, so two PRs that delete lines don't collide")
	}
}

func TestReadAllowlist(t *testing.T) {
	file := filepath.Join(t.TempDir(), "allowlist.txt")
	text := "# a comment\r\n\r\n  a   ->  b   # P01: why\r\nc calls time.Now\n#d -> e\nf calls os.Rename # removed by R02\n"
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readAllowlist(file)
	if err != nil {
		t.Fatal(err)
	}
	want := []entry{{key: "a -> b", line: 3}, {key: "c calls time.Now", line: 4}, {key: "f calls os.Rename", line: 6}}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
