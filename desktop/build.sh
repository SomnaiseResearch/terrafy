#!/usr/bin/env bash
# Builds Terrafy Desktop. On macOS it also makes build/Terrafy.app with its
# icon; elsewhere build/bin/terrafy-desktop. Needs Go, cgo and, on Linux,
# the GTK and WebKitGTK development packages (see desktop/README.md).
set -euo pipefail
cd "$(dirname "$0")"
version="${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
ldflags="-s -w -X github.com/SomnaiseResearch/terrafy/internal/buildinfo.Version=${version#v}"
mkdir -p build/bin
case "$(uname -s)" in
Darwin)
  CGO_ENABLED=1 CGO_LDFLAGS="-framework UniformTypeIdentifiers" \
    go build -tags desktop,production -ldflags "$ldflags" -o build/bin/Terrafy .
  app=build/Terrafy.app
  rm -rf "$app.tmp" && mkdir -p "$app.tmp/Contents/MacOS" "$app.tmp/Contents/Resources"
  cp build/bin/Terrafy "$app.tmp/Contents/MacOS/Terrafy"
  # The icon: the mark rendered by Quick Look, then every size iconutil wants.
  tmp=$(mktemp -d)
  qlmanage -t -s 1024 -o "$tmp" ../assets/mark.svg >/dev/null 2>&1
  set=$tmp/icon.iconset && mkdir -p "$set"
  for s in 16 32 128 256 512; do
    sips -z $s $s "$tmp/mark.svg.png" --out "$set/icon_${s}x${s}.png" >/dev/null
    sips -z $((s * 2)) $((s * 2)) "$tmp/mark.svg.png" --out "$set/icon_${s}x${s}@2x.png" >/dev/null
  done
  iconutil -c icns "$set" -o "$app.tmp/Contents/Resources/icon.icns"
  cat > "$app.tmp/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key><string>Terrafy</string>
  <key>CFBundleDisplayName</key><string>Terrafy</string>
  <key>CFBundleIdentifier</key><string>com.somnaiseresearch.terrafy</string>
  <key>CFBundleExecutable</key><string>Terrafy</string>
  <key>CFBundleIconFile</key><string>icon</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>${version#v}</string>
  <key>CFBundleVersion</key><string>${version#v}</string>
  <key>LSMinimumSystemVersion</key><string>11.0</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>LSApplicationCategoryType</key><string>public.app-category.developer-tools</string>
</dict>
</plist>
PLIST
  rm -rf "$tmp" "$app" && mv "$app.tmp" "$app"
  echo "built $app"
  ;;
*)
  CGO_ENABLED=1 go build -tags desktop,production,webkit2_41 -ldflags "$ldflags" -o build/bin/terrafy-desktop .
  echo "built build/bin/terrafy-desktop"
  ;;
esac
