#!/usr/bin/env bash
# Drives the frameless settings window on a Mac and records what the window server reports. GitHub's
# macOS runners have no hardware OpenGL, so run it on a real Mac.
# Usage: macos.sh <encre binary> <output dir>
set -uo pipefail

app=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
out=$2
mkdir -p "$out"
here=$(cd "$(dirname "$0")" && pwd)
swiftc -O "$here/mac_helper.swift" -o "$out/helper" || exit 1
helper=$out/helper
export HOME=$(mktemp -d)
results=$out/results.md
failed=0

note() { echo "$1" | tee -a "$results"; }
pass() { note "- PASS $1"; }
fail() { note "- FAIL $1"; failed=1; }
info() { note "- INFO $1"; }
shot() { screencapture -x "$out/$1.png" 2>/dev/null || info "screenshot $1 failed"; }

# window prints "x y w h onscreen", or "none".
window() { "$helper" window "$pid"; }

wait_shown() {
  for _ in $(seq 1 60); do
    read -r x y w h on < <(window)
    [ "${on:-0}" = 1 ] && return 0
    sleep 1
  done
  return 1
}

wait_hidden() {
  for _ in $(seq 1 20); do
    read -r _ _ _ _ on < <(window)
    [ "${on:-0}" = 0 ] && return 0
    sleep 0.5
  done
  return 1
}

alive() { kill -0 "$pid" 2>/dev/null; }

# A second launch hands over to the running copy, which shows its window.
relaunch() { "$app" >/dev/null 2>&1 & sleep 3; }

note "## macOS"
info "input trusted for accessibility: $("$helper" trusted)"

"$app" >"$out/encre.log" 2>&1 &
pid=$!
if wait_shown; then pass "settings window shows on first launch ($w x $h)"; else fail "settings window never showed"; shot no-window; exit 1; fi
sleep 2
shot 01-open

# The bar's buttons sit 6 px from the right edge, each 40 px wide; the bar is 40 px tall.
read -r x y w h on < <(window)
"$helper" drag $((x + 150)) $((y + 20)) $((x + 270)) $((y + 100))
sleep 1
read -r x2 y2 _ _ _ < <(window)
dx=$((x2 - x)); dy=$((y2 - y))
if [ "${dx#-}" -ge 110 ] && [ "${dx#-}" -le 130 ] && [ "${dy#-}" -ge 70 ] && [ "${dy#-}" -le 90 ]; then
  pass "dragging the title bar moved the window by ($dx, $dy), asked (120, 80)"
else
  fail "dragging the title bar moved the window by ($dx, $dy), asked (120, 80)"
fi
shot 02-dragged

read -r x y w h on < <(window)
"$helper" click $((x + w - 66)) $((y + 20))
if wait_hidden && alive; then pass "the click after a drag reached the minimize button; window minimized"; else fail "minimize did not take the window off screen"; fi
shot 03-minimized

relaunch
if wait_shown; then pass "a relaunch brought the minimized window back"; else fail "a relaunch did not bring the minimized window back"; fi

read -r x y w h on < <(window)
"$helper" click $((x + w - 26)) $((y + 20))
if wait_hidden && alive; then pass "the close button hid the window and Encre kept running"; else fail "the close button did not hide the window, or Encre quit"; fi
relaunch
wait_shown || fail "relaunch after close did not show the window"

read -r x y w h on < <(window)
"$helper" click $((x + w / 2)) $((y + h - 60))
"$helper" cmd w
if wait_hidden && alive; then pass "Cmd+W hid the window"; else fail "Cmd+W did not hide the window"; fi
relaunch
wait_shown || fail "relaunch after Cmd+W did not show the window"

read -r x y w h on < <(window)
"$helper" click $((x + w / 2)) $((y + h - 60))
"$helper" cmd q
sleep 2
if alive; then
  if wait_hidden; then pass "Cmd+Q in the window hid it and Encre kept running"; else fail "Cmd+Q left the window on screen"; fi
else
  fail "Cmd+Q in the window quit Encre"
fi
relaunch
wait_shown || fail "relaunch after Cmd+Q did not show the window"
sleep 1
shot 04-shown-again

info "the Dock's Quit (quit Apple Event): $("$helper" quit "$pid")"
for _ in $(seq 1 20); do alive || break; sleep 0.5; done
if alive; then fail "the quit Apple Event did not quit Encre"; kill "$pid"; else pass "the quit Apple Event quit Encre"; fi

# Reduce transparency is read at launch; the runner may refuse to change it.
if defaults write com.apple.universalaccess reduceTransparency -bool true 2>/dev/null; then
  "$app" >>"$out/encre.log" 2>&1 &
  pid=$!
  if wait_shown; then sleep 2; shot 05-reduce-transparency; info "Reduce transparency on: see 05-reduce-transparency.png (should be solid)"; fi
  kill "$pid" 2>/dev/null
  defaults write com.apple.universalaccess reduceTransparency -bool false 2>/dev/null
else
  info "could not turn on Reduce transparency on this runner"
fi

note ""
note "Screenshots to judge by eye: 01-open (no traffic lights, rounded corners, shadow, blur), 02-dragged, 04-shown-again."
exit $failed
