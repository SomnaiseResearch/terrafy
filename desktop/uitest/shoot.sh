#!/usr/bin/env bash
# Screenshots of the desktop interface in scripted states, in a headless
# Chrome: bash desktop/uitest/shoot.sh [outdir]. Nothing here ships.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
out="${1:-$here/shots}"
site=$(mktemp -d)
mkdir -p "$out"
cp -R "$here"/../../internal/gui/static/. "$site"/
cp "$here/mock.js" "$site/"
sed 's|<script type="module" src="app.js"></script>|<script src="mock.js"></script><script type="module" src="app.js"></script>|' "$site/index.html" > "$site/harness.html"
port=$(( 20000 + RANDOM % 20000 ))
python3 -I -m http.server "$port" --bind 127.0.0.1 --directory "$site" >/dev/null 2>&1 &
server=$!
trap 'kill $server 2>/dev/null; rm -rf "$site"' EXIT
sleep 0.6
chrome="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
for s in start working conversation expanded panel files git terminal approval light; do
  "$chrome" --headless=new --disable-gpu --hide-scrollbars --force-device-scale-factor=1 --window-size=1440,900 \
    --virtual-time-budget=2500 --screenshot="$out/$s.png" "http://127.0.0.1:$port/harness.html#$s" >/dev/null 2>&1 || true
done
ls "$out"
