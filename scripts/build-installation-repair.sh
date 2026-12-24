#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BUNDLE="$1"
ARCH="$2"
ICON="$3"
CONTENTS="$BUNDLE/Contents"
mkdir -p "$CONTENTS/MacOS" "$CONTENTS/Resources"
cp "$ROOT/apps/repair/Info.plist" "$CONTENTS/Info.plist"
/usr/bin/plutil -replace CFBundleShortVersionString -string "$OPENSURGE_VERSION" "$CONTENTS/Info.plist"
/usr/bin/plutil -insert OpenSurgeReleaseTag -string "$OPENSURGE_RELEASE_TAG" "$CONTENTS/Info.plist"
cp "$ICON" "$CONTENTS/Resources/OpenSurgeAppIcon.icns"
cp "$ROOT/apps/repair/services.sh" "$ROOT/packaging/pkg-scripts/installer-services.sh" "$CONTENTS/Resources/"
xcrun swiftc -target "$ARCH-apple-macosx13.0" -O -module-cache-path "${CLANG_MODULE_CACHE_PATH:-$ROOT/bin/swift-cache}" \
  "$ROOT/apps/repair/Diagnosis.swift" "$ROOT/apps/repair/RepairApp.swift" -o "$CONTENTS/MacOS/OpenSurgeRepair"
/usr/bin/codesign --force --sign - --timestamp=none "$BUNDLE"
