#!/bin/sh
# Runs the end-to-end scenarios: real agentctl decks side by side on
# 127.0.0.1 (see docs/e2e.md). Extra arguments go to go test, for example
#   backend/test/e2e/run.sh -run 'TestScenarios/join$'
#   backend/test/e2e/run.sh -args -before /path/to/older/agentctl
set -eu
cd "$(dirname "$0")/../.."
# The decks never see this terminal's tmux.
unset TMUX TMUX_PANE

# The run's folder is made here, so whatever happens to go test (a
# -timeout panic, Ctrl-C), the trap stops what the run wrote down there:
# each deck's process group (pids/<pid>) and each tmux server
# (tmux/<socket>). Nothing else is touched.
root=$(mktemp -d "${TMPDIR:-/tmp}/e2e.XXXXXX")
root=$(cd "$root" && pwd -P)
cleanup() {
	for f in "$root"/pids/*; do
		[ -f "$f" ] || continue
		pid=$(basename "$f")
		case "$pid" in '' | *[!0-9]* | 0 | 1) continue ;; esac
		# Only if that process is still one of ours: an agentctl (any build)
		# serve, working in a folder of this run (each deck works in its home).
		ps -o command= -p "$pid" 2>/dev/null | grep -q "agentctl[^ ]* serve" || continue
		cwd=$(readlink "/proc/$pid/cwd" 2>/dev/null || lsof -a -p "$pid" -d cwd -Fn 2>/dev/null | sed -n 's/^n//p')
		case "$cwd" in
			"$root"/*) kill -KILL -- "-$pid" 2>/dev/null || true ;;
		esac
	done
	for f in "$root"/tmux/*; do
		[ -f "$f" ] || continue
		read -r dir sock < "$f" || true
		[ -n "${sock:-}" ] && TMUX_TMPDIR="$dir" "$root/bin/tmux" -L "$sock" kill-server 2>/dev/null || true
	done
	if [ -z "${E2E_KEEP:-}" ]; then rm -rf "$root"; else echo "e2e: decks kept in $root"; fi
}
trap cleanup EXIT
trap 'exit 130' INT TERM

E2E_DIR="$root" go test -tags e2e -count=1 -timeout 20m -v ./test/e2e "$@"
