package term

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/proc"
)

// process is what raise needs of a line in /proc/<pid>/stat.
type process struct {
	parent int
	tty    uint64 // the controlling terminal's device number, 0 for none
}

// hyprlandWindow is a window as `hyprctl clients -j` lists it.
type hyprlandWindow struct {
	Address string `json:"address"`
	PID     int    `json:"pid"`
	Recent  int    `json:"focusHistoryID"` // 0 is the window used last
}

var windowAddressRe = regexp.MustCompile(`^0x[0-9a-f]+$`)

// raise brings up the window of the terminal emulator that shows tty. Only
// Hyprland is supported: Wayland has no way to do it that works everywhere.
func raise(tty string) error {
	info, err := os.Stat(tty)
	if err != nil {
		return err
	}

	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("can't read the terminal's device number")
	}

	// Instance 0 rather than the environment's: the service can start before
	// Hyprland does, and then has no HYPRLAND_INSTANCE_SIGNATURE.
	listing, err := proc.Output(3*time.Second, "hyprctl", "--instance", "0", "-j", "clients")
	if err != nil {
		return errors.New("bringing up a terminal window works only on Hyprland for now")
	}

	var windows []hyprlandWindow
	if err := json.Unmarshal(listing, &windows); err != nil {
		return fmt.Errorf("hyprctl clients: %v", err)
	}

	address := windowOf(uint64(stat.Rdev), processes("/proc"), windows)
	if !windowAddressRe.MatchString(address) {
		return errors.New("no window shows this terminal")
	}

	return focusWindow(address)
}

// focusWindow focuses a Hyprland window. A Lua configuration changes the
// syntax of dispatch, so the classic one is tried when Lua's is refused.
func focusWindow(address string) error {
	reply, err := proc.Output(3*time.Second, "hyprctl", "--instance", "0", "dispatch", `hl.dsp.focus({ window = "address:`+address+`" })`)
	if err == nil && strings.TrimSpace(string(reply)) == "ok" {
		return nil
	}

	reply, err = proc.Output(3*time.Second, "hyprctl", "--instance", "0", "dispatch", "focuswindow", "address:"+address)
	if err != nil {
		return fmt.Errorf("hyprctl dispatch: %v", err)
	}

	if answer := strings.TrimSpace(string(reply)); answer != "ok" {
		return fmt.Errorf("hyprctl dispatch: %s", answer)
	}

	return nil
}

// windowOf finds the window whose process is an ancestor of one running on
// the terminal, "" if none is. When an emulator has several windows in one
// process, it is the one used last.
func windowOf(tty uint64, running map[int]process, windows []hyprlandWindow) string {
	for pid, candidate := range running {
		if candidate.tty != tty {
			continue
		}

		// Up to 64 parents: a listing taken while processes come and go could loop.
		for depth := 0; depth < 64 && pid > 1; depth++ {
			var found *hyprlandWindow

			for i := range windows {
				if windows[i].PID == pid && (found == nil || windows[i].Recent < found.Recent) {
					found = &windows[i]
				}
			}

			if found != nil {
				return found.Address
			}

			pid = running[pid].parent
		}
	}

	return ""
}

// processes reads every process's parent and terminal from a /proc folder.
func processes(root string) map[int]process {
	running := map[int]process{}
	files, _ := filepath.Glob(filepath.Join(root, "[0-9]*", "stat"))

	for _, file := range files {
		pid, err := strconv.Atoi(filepath.Base(filepath.Dir(file)))
		if err != nil {
			continue
		}

		line, err := os.ReadFile(file)
		if err != nil {
			continue // it ended meanwhile
		}

		if parsed, ok := parseStat(string(line)); ok {
			running[pid] = parsed
		}
	}

	return running
}

// parseStat reads "pid (name) state parent group session tty …". The name can
// hold spaces and brackets, so the fields count from its last bracket.
func parseStat(line string) (process, bool) {
	end := strings.LastIndexByte(line, ')')
	if end < 0 {
		return process{}, false
	}

	fields := strings.Fields(line[end+1:])
	if len(fields) < 5 {
		return process{}, false
	}

	parent, parentErr := strconv.Atoi(fields[1])
	tty, ttyErr := strconv.ParseInt(fields[4], 10, 32)

	return process{parent: parent, tty: uint64(uint32(tty))}, parentErr == nil && ttyErr == nil
}
