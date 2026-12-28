#!/bin/bash
# Smoke test for the Linux tray app, headless: a fake tray (StatusNotifierWatcher)
# and a fake daemon (the fixture fleet on a unix socket), then the icon, its
# menu and the deck window are checked over D-Bus and X11.
#
# Needs a built bundle (flutter build linux --release in clients/macos), and
# xvfb, xdotool, python3-gi and gdbus. Settings is checked either way the app
# was built: in its own window (WebKitGTK) or handed to the browser (xdg-open,
# here a stand-in that writes down the address). Run from anywhere:
#   xvfb-run -a dbus-run-session -- clients/macos/linux/test/smoke.sh
set -u
here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../../../.." && pwd)"
app="$(ls -d "$here"/../../build/linux/*/release/bundle/agents-deck 2>/dev/null | head -1)"
[ -x "$app" ] || { echo "no bundle: run flutter build linux --release in clients/macos" >&2; exit 1; }

tmp="$(mktemp -d)"
export HOME="$tmp/home" AGENTSTERM_HOME="$tmp/data"
mkdir -p "$HOME" "$AGENTSTERM_HOME" "$tmp/bin"
# The pretend dashboard's port, and a browser that only writes down the address.
web_port=$((20000 + RANDOM % 20000))
echo "{\"localAddr\": \"127.0.0.1:$web_port\"}" >"$AGENTSTERM_HOME/config.json"
printf '#!/bin/sh\necho "$1" >>"%s"\n' "$tmp/opened" >"$tmp/bin/xdg-open"
chmod +x "$tmp/bin/xdg-open"
export PATH="$tmp/bin:$PATH" BROWSER="$tmp/bin/xdg-open"
pids=()
cleanup() { kill "${pids[@]}" 2>/dev/null; pkill -x agents-deck 2>/dev/null; rm -rf "$tmp"; }
trap cleanup EXIT

fail=0
check() {
  if eval "$2"; then echo "ok   $1"; else echo "FAIL $1"; fail=1; fi
}
visible() { xdotool search --onlyvisible --name '^agents deck$' >/dev/null 2>&1; }
# The deck window exists, shown or not: the app has built it and started its
# 3 second wait for a tray. A cold start on a CI runner can take several
# seconds before that, so the checks below count from here, not from launch.
built() { xdotool search --name '^agents deck$' >/dev/null 2>&1; }
# Waits up to $1 seconds for the condition in $2.
wait_for() {
  local i
  for ((i = 0; i < $1 * 10; i++)); do eval "$2" && return 0; sleep 0.1; done
  return 1
}

echo "-- without a tray, the deck opens by itself"
"$app" >"$tmp/app1.log" 2>&1 &
p=$!
t0=$SECONDS
check "the deck window is built" "wait_for 30 built"
echo "     (built after about $((SECONDS - t0))s)"
check "hidden at first" "! visible"
check "says why" "wait_for 15 \"grep -q 'no system tray' '$tmp/app1.log'\""
check "shown when no tray turns up" "wait_for 5 visible"
kill $p; wait $p 2>/dev/null

echo "-- started at login (--background), it waits for the tray"
"$app" --background >"$tmp/app0.log" 2>&1 &
p=$!
check "the deck window is built" "wait_for 30 built"
# Past the 3 seconds a normal start waits for the tray.
sleep 4.5
check "still hidden" "! visible"
kill $p; wait $p 2>/dev/null

echo "-- with a tray and a daemon"
python3 "$here/fake_daemon.py" "$AGENTSTERM_HOME/agentd.sock" "$repo/docs/fixtures/state.json" "$web_port" >"$tmp/daemon.log" 2>&1 &
pids+=($!)
python3 "$here/fake_watcher.py" "$tmp/registered" >"$tmp/watcher.log" 2>&1 &
pids+=($!)
wait_for 5 "[ -S '$AGENTSTERM_HOME/agentd.sock' ]"
"$app" >"$tmp/app2.log" 2>&1 &
p=$!
check "the icon registers with the tray" "wait_for 10 \"grep -qs '^org.kde.StatusNotifierItem-' '$tmp/registered'\""
svc="$(head -1 "$tmp/registered" 2>/dev/null)"
check "the deck stays hidden" "! visible"
check "the app reads the daemon" "wait_for 10 \"grep -q 'sent state' '$tmp/daemon.log'\""
check "the status line asks the service" "wait_for 10 \"grep -q 'sent system' '$tmp/daemon.log'\""
prop() {
  gdbus call --session -d "$svc" -o /StatusNotifierItem \
    -m org.freedesktop.DBus.Properties.Get org.kde.StatusNotifierItem "$1"
}
layout() {
  gdbus call --session -d "$svc" -o /MenuBar -m com.canonical.dbusmenu.GetLayout -- 0 -1 '[]'
}
# The fixture has agents waiting for an answer.
check "the icon asks for attention" "wait_for 5 \"prop Status | grep -q NeedsAttention\""
check "the tooltip counts them" "prop ToolTip | grep -q 'need'"
check "pixmaps at panel sizes" "prop IconPixmap | grep -q '(22, 22,'"
check "the menu has Quit" "layout | grep -q 'Quit agents deck'"
check "the menu has the dashboard" "layout | grep -q 'Open the dashboard in your browser'"
check "the menu has Settings" "layout | grep -q \"'Settings\""

gdbus call --session -d "$svc" -o /StatusNotifierItem -m org.kde.StatusNotifierItem.Activate 100 0 >/dev/null
check "a click opens the deck" "wait_for 3 visible"
wid="$(xdotool search --onlyvisible --name '^agents deck$' | head -1)"
check "the deck is 440 wide, 472 high with the status line" "xdotool getwindowgeometry '$wid' | grep -q 'Geometry: 440x472'"
xdotool windowfocus --sync "$wid" key Escape
check "Esc puts it away" "wait_for 3 '! visible'"
gdbus call --session -d "$svc" -o /StatusNotifierItem -m org.kde.StatusNotifierItem.Activate 100 0 >/dev/null
check "a click opens it again" "wait_for 3 visible"
gdbus call --session -d "$svc" -o /StatusNotifierItem -m org.kde.StatusNotifierItem.Activate 100 0 >/dev/null
check "another click puts it away" "wait_for 3 '! visible'"

# Settings… in the menu: a login code from the service, then the Settings
# window (WebKitGTK) or the browser.
settings_win() { xdotool search --onlyvisible --name '^agents deck Settings$' >/dev/null 2>&1; }
gdbus call --session -d "$svc" -o /MenuBar -m com.canonical.dbusmenu.Event 5 clicked '<0>' 0 >/dev/null
check "Settings… asks the service for a login code" "wait_for 5 \"grep -q 'login code' '$tmp/daemon.log'\""
if wait_for 10 "settings_win || [ -s '$tmp/opened' ]"; then
  if settings_win; then
    echo "     (Settings window, WebKitGTK)"
    check "it logs in with the code" "wait_for 10 \"grep -q 'web: GET /login?code=smoke-code&next=%2Fsettings' '$tmp/daemon.log'\""
    check "and goes on to Settings" "wait_for 10 \"grep -q 'web: GET /settings' '$tmp/daemon.log'\""
    sw="$(xdotool search --onlyvisible --name '^agents deck Settings$' | head -1)"
    xdotool windowfocus --sync "$sw" key ctrl+w
    check "Ctrl+W closes it" "wait_for 3 '! settings_win'"
  else
    echo "     (no WebKitGTK: the browser)"
    check "the browser gets the login link" "grep -q '^http://127.0.0.1:$web_port/login?code=smoke-code&next=%2Fsettings#general$' '$tmp/opened'"
  fi
else
  check "Settings opened" "false"
fi

"$app" >"$tmp/app3.log" 2>&1
check "starting it again opens the running deck" "wait_for 3 visible"
check "and leaves one copy running" "[ \"\$(pgrep -c -x agents-deck)\" = 1 ]"

gdbus call --session -d "$svc" -o /MenuBar -m com.canonical.dbusmenu.Event 4 clicked '<0>' 0 >/dev/null
check "Quit in the menu ends the app" "wait_for 3 '! kill -0 $p 2>/dev/null'"
wait $p
check "cleanly" "[ $? = 0 ]"

if [ "$fail" != 0 ]; then
  for n in 1 0 2; do
    echo "-- app log $n"
    cat "$tmp/app$n.log"
  done
fi
exit $fail
