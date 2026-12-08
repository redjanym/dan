#!/usr/bin/env bash
# Builds Dan.app (universal: Apple silicon + Intel) and packages it as a DMG
# and a zip in app/build/.
#
#   VERSION=1.2.3 ./scripts/build-app.sh
#
# Optional environment:
#   ARCHS              architectures to build (default "arm64 x86_64")
#   BUILD_NUMBER       CFBundleVersion (default: 1)
#   SIGN_IDENTITY      "Developer ID Application: …" to sign for distribution;
#                      without it the app is ad-hoc signed (fine for local use).
#   NOTARIZE=1         notarize and staple the DMG (needs APPLE_ID,
#                      APPLE_TEAM_ID and APPLE_APP_PASSWORD).
set -euo pipefail

cd "$(dirname "$0")/.."
ROOT=$(pwd)
VERSION=${VERSION:-0.0.0-dev}
VERSION=${VERSION#v}
BUILD_NUMBER=${BUILD_NUMBER:-1}
ARCHS=${ARCHS:-"arm64 x86_64"}
OUT="$ROOT/build"
APP="$OUT/Dan.app"

arch_flags=()
for arch in $ARCHS; do arch_flags+=(--arch "$arch"); done

echo "==> Building Dan $VERSION for: $ARCHS"
swift build -c release --product Dan "${arch_flags[@]}"
BIN_DIR=$(swift build -c release --product Dan "${arch_flags[@]}" --show-bin-path)

echo "==> Assembling $APP"
rm -rf "$OUT"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
cp "$BIN_DIR/Dan" "$APP/Contents/MacOS/Dan"
sed -e "s/__VERSION__/$VERSION/" -e "s/__BUILD__/$BUILD_NUMBER/" Resources/Info.plist > "$APP/Contents/Info.plist"
printf 'APPL????' > "$APP/Contents/PkgInfo"

echo "==> Making the icon"
ICONSET="$OUT/AppIcon.iconset"
mkdir -p "$ICONSET"
for size in 16 32 128 256 512; do
  sips -z $size $size Resources/AppIcon.png --out "$ICONSET/icon_${size}x${size}.png" >/dev/null
  double=$((size * 2))
  sips -z $double $double Resources/AppIcon.png --out "$ICONSET/icon_${size}x${size}@2x.png" >/dev/null
done
iconutil -c icns "$ICONSET" -o "$APP/Contents/Resources/AppIcon.icns"
rm -rf "$ICONSET"

echo "==> Signing"
if [[ -n "${SIGN_IDENTITY:-}" ]]; then
  codesign --force --options runtime --timestamp \
    --entitlements Resources/Dan.entitlements --sign "$SIGN_IDENTITY" "$APP"
else
  echo "    (no SIGN_IDENTITY: ad-hoc signature)"
  codesign --force --options runtime --entitlements Resources/Dan.entitlements --sign - "$APP"
fi
codesign --verify --strict --verbose=2 "$APP"
lipo -info "$APP/Contents/MacOS/Dan"

echo "==> Packaging the DMG"
STAGING="$OUT/dmg"
mkdir -p "$STAGING"
cp -R "$APP" "$STAGING/"
ln -s /Applications "$STAGING/Applications"
hdiutil create -volname "Dan" -srcfolder "$STAGING" -ov -format UDZO "$OUT/Dan.dmg" >/dev/null
rm -rf "$STAGING"
if [[ -n "${SIGN_IDENTITY:-}" ]]; then
  codesign --force --timestamp --sign "$SIGN_IDENTITY" "$OUT/Dan.dmg"
fi

if [[ "${NOTARIZE:-0}" == "1" ]]; then
  echo "==> Notarizing"
  xcrun notarytool submit "$OUT/Dan.dmg" \
    --apple-id "$APPLE_ID" --team-id "$APPLE_TEAM_ID" --password "$APPLE_APP_PASSWORD" --wait
  xcrun stapler staple "$OUT/Dan.dmg"
  # The DMG's notarization also covers the app inside it.
  xcrun stapler staple "$APP" || echo "    (could not staple the app itself; Gatekeeper will check online)"
fi

echo "==> Packaging the zip"
ditto -c -k --keepParent "$APP" "$OUT/Dan.zip"

(cd "$OUT" && shasum -a 256 Dan.dmg Dan.zip | tee SHA256SUMS)
echo "==> Done: $OUT/Dan.dmg, $OUT/Dan.zip"
