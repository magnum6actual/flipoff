#!/usr/bin/env bash
# Archive, sign and upload Flipboard for tvOS to App Store Connect.
#
#   scripts/release.sh upload   # archive + upload to App Store Connect (TestFlight)
#   scripts/release.sh export   # archive + write a signed .ipa to build/export (no upload)
#
# Environment:
#   APPLE_TEAM_ID     (required) 10-character team ID from developer.apple.com › Membership
#   VERSION           marketing version, e.g. 1.2.0 (default: keep the project's)
#   BUILD_NUMBER      must increase with every upload (default: UTC timestamp)
#   ASC_KEY_ID, ASC_ISSUER_ID, ASC_KEY_PATH
#                     App Store Connect API key used for signing and upload.
#                     Optional on a Mac where Xcode is signed in to your Apple ID.
set -euo pipefail
cd "$(dirname "$0")/.."

ACTION=${1:-upload}
case "$ACTION" in
  upload) DESTINATION=upload ;;
  export) DESTINATION=export ;;
  *) echo "usage: $0 [upload|export]" >&2; exit 2 ;;
esac

: "${APPLE_TEAM_ID:?Set APPLE_TEAM_ID to your 10-character Apple Developer team ID}"
BUILD_NUMBER=${BUILD_NUMBER:-$(date -u +%Y%m%d%H%M)}

AUTH=(-allowProvisioningUpdates)
if [[ -n "${ASC_KEY_ID:-}" ]]; then
  : "${ASC_ISSUER_ID:?ASC_ISSUER_ID is required with ASC_KEY_ID}"
  ASC_KEY_PATH=${ASC_KEY_PATH:-$HOME/.appstoreconnect/private_keys/AuthKey_${ASC_KEY_ID}.p8}
  [[ -f "$ASC_KEY_PATH" ]] || { echo "API key not found at $ASC_KEY_PATH" >&2; exit 1; }
  AUTH+=(-authenticationKeyPath "$ASC_KEY_PATH" -authenticationKeyID "$ASC_KEY_ID" -authenticationKeyIssuerID "$ASC_ISSUER_ID")
else
  echo "No ASC_KEY_ID: using the Apple ID signed in to Xcode for signing and upload."
fi

SETTINGS=(DEVELOPMENT_TEAM="$APPLE_TEAM_ID" CODE_SIGN_STYLE=Automatic CURRENT_PROJECT_VERSION="$BUILD_NUMBER")
[[ -n "${VERSION:-}" ]] && SETTINGS+=(MARKETING_VERSION="$VERSION")

rm -rf build/Flipboard.xcarchive build/export
mkdir -p build

echo "==> Archiving Flipboard ${VERSION:-(project version)} build $BUILD_NUMBER"
xcodebuild archive \
  -project Flipboard.xcodeproj -scheme Flipboard -configuration Release \
  -destination 'generic/platform=tvOS' \
  -archivePath build/Flipboard.xcarchive \
  "${AUTH[@]}" "${SETTINGS[@]}"

sed -e "s/__TEAM_ID__/$APPLE_TEAM_ID/" -e "s/__DESTINATION__/$DESTINATION/" ExportOptions.plist > build/ExportOptions.plist

echo "==> Exporting ($DESTINATION)"
xcodebuild -exportArchive \
  -archivePath build/Flipboard.xcarchive \
  -exportOptionsPlist build/ExportOptions.plist \
  -exportPath build/export \
  "${AUTH[@]}"

if [[ "$DESTINATION" == upload ]]; then
  echo "==> Uploaded build $BUILD_NUMBER. It shows up in App Store Connect › TestFlight after processing (usually 5-30 min)."
else
  echo "==> Signed package in build/export"
fi
