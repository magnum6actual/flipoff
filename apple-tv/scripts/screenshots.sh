#!/usr/bin/env bash
# Takes the App Store screenshots of the Apple TV app in the tvOS simulator.
#
# Runs on a Mac with Xcode and Go. It builds the server and a Debug build of
# the app, starts the server on this Mac, points the app at it, puts each
# scene on the board through the server's API and saves a screenshot.
#
#   apple-tv/scripts/screenshots.sh [output dir]   (default: apple-tv/store/en-US/screenshots)
#
# Writes 3840x2160 PNGs plus 1920x1080 copies in a 1080p/ folder.
set -euo pipefail

here="$(cd "$(dirname "$0")/.." && pwd)"
repo="$(cd "$here/.." && pwd)"
out="${1:-$here/store/en-US/screenshots}"
mkdir -p "$out/1080p"
work="$(mktemp -d)"
port=3547
api="http://127.0.0.1:$port/api"
bundle=io.cardboardbox.flipboard

log() { printf '\n== %s\n' "$*"; }

log "Build the server"
(cd "$repo/server" && go build -o "$work/flipboardd" ./cmd/flipboardd)

log "Start the server"
"$work/flipboardd" serve --data "$work/data" --port "$port" --password "" >"$work/server.log" 2>&1 &
server_pid=$!
trap 'kill $server_pid 2>/dev/null || true; xcrun simctl shutdown "${udid:-none}" >/dev/null 2>&1 || true' EXIT
for _ in $(seq 1 50); do curl -fs "http://127.0.0.1:$port/healthz" >/dev/null && break; sleep 0.2; done

call() { curl -fsS -X "$1" "$api/$2" -H 'Content-Type: application/json' -d "$3" >/dev/null; }
call PUT settings '{"name":"Living Room","weather":{"location":"New York, NY","units":"imperial","everyMinutes":0,"seconds":20}}'
call PUT messages '[{"text":"Good design is\ngood business\n- Thomas Watson","enabled":true}]'

log "Build the app for the simulator"
(cd "$here" && xcodebuild -project Flipboard.xcodeproj -scheme Flipboard -configuration Debug \
  -sdk appletvsimulator -destination 'generic/platform=tvOS Simulator' \
  -derivedDataPath "$work/dd" CODE_SIGNING_ALLOWED=NO build | tail -n 20)
app="$(ls -d "$work"/dd/Build/Products/Debug-appletvsimulator/*.app | head -n 1)"

log "Boot an Apple TV 4K simulator"
runtime="$(xcrun simctl list runtimes -j | python3 -c '
import json,sys
rs=[r for r in json.load(sys.stdin)["runtimes"] if r["platform"]=="tvOS" and r["isAvailable"]]
print(rs[-1]["identifier"] if rs else "")')"
if [ -z "$runtime" ]; then
  xcodebuild -downloadPlatform tvOS
  runtime="$(xcrun simctl list runtimes -j | python3 -c '
import json,sys
rs=[r for r in json.load(sys.stdin)["runtimes"] if r["platform"]=="tvOS" and r["isAvailable"]]
print(rs[-1]["identifier"])')"
fi
devtype="$(xcrun simctl list devicetypes -j | python3 -c '
import json,sys
ts=[t for t in json.load(sys.stdin)["devicetypes"] if t["name"].startswith("Apple TV 4K")]
print(ts[-1]["identifier"])')"
udid="$(xcrun simctl create "Clatterbox Screenshots" "$devtype" "$runtime")"
xcrun simctl boot "$udid"
xcrun simctl bootstatus "$udid" -b
xcrun simctl install "$udid" "$app"

launch() {
  xcrun simctl terminate "$udid" "$bundle" >/dev/null 2>&1 || true
  xcrun simctl launch "$udid" "$bundle" -manualAddress "127.0.0.1:$port" "$@" >/dev/null
}
shot() {
  sleep "${2:-12}"
  xcrun simctl io "$udid" screenshot --type=png "$out/$1.png"
  sips -z 1080 1920 "$out/$1.png" --out "$out/1080p/$1.png" >/dev/null
  echo "saved $1"
}

log "Take the screenshots"
launch
call POST show '{"text":"Good morning\n\nCoffee is ready","seconds":600}'
shot 1-message 15

call POST show '{"picture":[
  "......RRRRRRRRRR......",
  "....RROOOOOOOOOORR....",
  "...ROOYYYYYYYYYYOOR...",
  "..ROYYGGGGGGGGGGYYOR..",
  ".ROYGGBBBBBBBBBBGGYOR."],"seconds":600}'
shot 2-picture

if call POST feed '{"feed":"weather","seconds":600}'; then
  shot 3-weather 15
else
  echo "weather feed unavailable, skipping"
fi

call POST show '{"text":"Dinner at 7\n\nTacos tonight","seconds":600}'
launch -uiShowInfo
shot 4-info 15

launch -uiShowPicker
shot 5-servers 10

echo
cat "$work/server.log" | tail -n 20
ls -l "$out" "$out/1080p"
