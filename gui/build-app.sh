#!/bin/sh
# Builds gui/Puffin.app: the release binary and the resource bundles it
# reads, in the shape the Finder and the Dock expect.
set -e
cd "$(dirname "$0")"
swift build -c release
bin=$(swift build -c release --show-bin-path)
app=Puffin.app
rm -rf "$app"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
cp "$bin/Puffin" "$app/Contents/MacOS/Puffin"
# The terminal looks for its resource bundle in the app's Resources.
for bundle in "$bin"/*.bundle; do
    [ -e "$bundle" ] && cp -R "$bundle" "$app/Contents/Resources/"
done
# Drawn by icon.swift, which is run again only when the icon changes.
cp AppIcon.icns "$app/Contents/Resources/"
cat > "$app/Contents/Info.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>CFBundleName</key><string>Puffin</string>
    <key>CFBundleIdentifier</key><string>dev.puffin.gui</string>
    <key>CFBundleExecutable</key><string>Puffin</string>
    <key>CFBundleIconFile</key><string>AppIcon</string>
    <key>CFBundlePackageType</key><string>APPL</string>
    <key>CFBundleShortVersionString</key><string>0.1</string>
    <key>LSMinimumSystemVersion</key><string>14.0</string>
    <key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
PLIST
codesign --force --deep -s - "$app" >/dev/null 2>&1 || true
echo "$PWD/$app"
