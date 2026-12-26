#!/bin/sh
# Runs the end-to-end scenarios: real agentctl decks side by side on
# 127.0.0.1 (see docs/e2e.md). Extra arguments go to go test, for example
#   backend/test/e2e/run.sh -run 'TestScenarios/join$'
#   backend/test/e2e/run.sh -args -before /path/to/older/agentctl
set -eu
cd "$(dirname "$0")/../.."
# The decks never see this terminal's tmux, and keep their temporary
# folders short (a deck's socket path must stay under 100 bytes).
unset TMUX TMUX_PANE
exec go test -tags e2e -count=1 -timeout 20m -v ./test/e2e "$@"
