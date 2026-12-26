#!/usr/bin/env bash
set -euo pipefail
export COPYFILE_DISABLE=1

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CONFIG="${OPENSURGE_CONFIG:-$ROOT/examples/config.example.yaml}"
# A version string does not identify the applied patch. The builder below
# checks cache provenance and the binary digest before reusing an executable.
if [[ -n "${OPENSURGE_MIHOMO_BINARY:-}" ]]; then
  echo "prebuilt mihomo is not accepted; unset OPENSURGE_MIHOMO_BINARY (use OPENSURGE_MIHOMO_CACHE_DIR for a verified build cache)" >&2
  exit 1
fi
DNSMASQ="${OPENSURGE_DNSMASQ_BINARY:-$(command -v dnsmasq || true)}"
VERSION="${OPENSURGE_VERSION:-0.3.5}"
BUILD_NUMBER="${OPENSURGE_BUILD_NUMBER:-1}"
RELEASE_TAG="${OPENSURGE_RELEASE_TAG:-v$VERSION}"
APP_ARCH="${OPENSURGE_APP_ARCH:-$(uname -m)}"
ARTIFACTS="$ROOT/artifacts/gui-installer"
OUTPUT="${OPENSURGE_PKG_OUTPUT:-$ARTIFACTS/OpenSurge-for-Mac-$VERSION.pkg}"
[[ ! -e "$OUTPUT" ]] || { echo "package already exists; choose OPENSURGE_PKG_OUTPUT: $OUTPUT" >&2; exit 1; }
mkdir -p "$ARTIFACTS" "$(dirname "$OUTPUT")"
STAGING="$(mktemp -d "$ARTIFACTS/.build.XXXXXX")"
trap 'rm -rf "$STAGING"' EXIT
PAYLOAD="$STAGING/payload"
PKG_SCRIPTS="$STAGING/pkg-scripts"
INSTALL_ROOT="/Library/Application Support/OpenSurge"
APP_ROOT="$PAYLOAD$INSTALL_ROOT"
LICENSE_ROOT="$APP_ROOT/share/licenses"
MIHOMO="$STAGING/mihomo"
GO_BIN="${GO_BIN:-$(command -v go || true)}"
NODE_BIN="${NODE_BIN:-$(command -v node || true)}"
PNPM_BIN="${PNPM_BIN:-$(command -v pnpm || true)}"
export GOCACHE="${GOCACHE:-/private/tmp/opensurge-gui-build-cache}"
export OPENSURGE_VERSION="$VERSION"
export OPENSURGE_BUILD_NUMBER="$BUILD_NUMBER"
export OPENSURGE_RELEASE_TAG="$RELEASE_TAG"
case "$APP_ARCH" in
  arm64) GO_ARCH=arm64 ;;
  x86_64) GO_ARCH=amd64 ;;
  *) echo "unsupported OpenSurge app architecture: $APP_ARCH" >&2; exit 1 ;;
esac
export OPENSURGE_APP_ARCH="$APP_ARCH"

[[ -x "$GO_BIN" ]] || { echo "Go toolchain not found; set GO_BIN" >&2; exit 1; }
[[ -x "$NODE_BIN" ]] || { echo "Node.js not found; set NODE_BIN" >&2; exit 1; }
[[ -x "$PNPM_BIN" ]] || { echo "pnpm not found; set PNPM_BIN" >&2; exit 1; }
[[ -f "$CONFIG" ]] || { echo "Config not found: $CONFIG" >&2; exit 1; }
[[ -x "$DNSMASQ" ]] || { echo "dnsmasq binary not found: $DNSMASQ" >&2; exit 1; }

OPENSURGE_MIHOMO_OUTPUT="$MIHOMO" OPENSURGE_MIHOMO_ARCH="$APP_ARCH" \
  "$ROOT/scripts/build-opensurge-mihomo.sh"
# Inspect the exact executable that will be copied into the payload. The probe
# cannot create a TUN or change host routes, even if the builder runs as root.
# Check provider identity with two local fixtures and a prepared controller.
cd "$ROOT"
OMG_PREPARED_MIHOMO_BINARY="$MIHOMO" "$GO_BIN" test ./internal/mihomo \
  -run '^Test(MacTUNIPv6Config|PreparedProviderIdentity)RealCore$' -count=1

cd "$ROOT/web"
export PATH="$(dirname "$NODE_BIN"):$PATH"
"$PNPM_BIN" run test
"$PNPM_BIN" run build
cd "$ROOT"
"$GO_BIN" test ./...
"$GO_BIN" run ./cmd/opensurge-install-config --source "$CONFIG" --validate-package-source
mkdir -p "$ROOT/bin"
GOOS=darwin GOARCH="$GO_ARCH" CGO_ENABLED=0 "$GO_BIN" build -trimpath \
  -ldflags "-X 'main.defaultConfigPath=$INSTALL_ROOT/config.yaml'" -o "$STAGING/omg" ./cmd/omg
if [[ "$APP_ARCH" == "$(uname -m)" ]]; then
  cli_help="$("$STAGING/omg" status -h 2>&1 || true)"
  grep -Fq "(default \"$INSTALL_ROOT/config.yaml\")" <<<"$cli_help" || {
    echo "packaged omg must default to the installed gateway config" >&2
    exit 1
  }
fi
GOOS=darwin GOARCH="$GO_ARCH" CGO_ENABLED=0 "$GO_BIN" build -trimpath -o "$ROOT/bin/opensurge-control" ./cmd/opensurge-control
GOOS=darwin GOARCH="$GO_ARCH" CGO_ENABLED=0 "$GO_BIN" build -trimpath -o "$ROOT/bin/opensurge-helper" ./cmd/opensurge-helper
GOOS=darwin GOARCH="$GO_ARCH" CGO_ENABLED=0 "$GO_BIN" build -trimpath -o "$ROOT/bin/opensurge-install-config" ./cmd/opensurge-install-config
GOOS=darwin GOARCH="$GO_ARCH" CGO_ENABLED=0 "$GO_BIN" build -trimpath -o "$ROOT/bin/opensurge-network" ./cmd/opensurge-network
"$ROOT/scripts/build-desktop-app.sh" production

mkdir -p "$APP_ROOT/bin" "$APP_ROOT/share" "$LICENSE_ROOT" "$PAYLOAD/Library/PrivilegedHelperTools" "$PAYLOAD/Applications" "$PKG_SCRIPTS"
ditto --norsrc --noextattr "$ROOT/packaging/pkg-scripts" "$PKG_SCRIPTS"
install -m 0755 "$STAGING/omg" "$PKG_SCRIPTS/omg-recovery"
install -m 0755 "$MIHOMO" "$APP_ROOT/bin/mihomo"
install -m 0755 "$DNSMASQ" "$APP_ROOT/bin/dnsmasq"
install -m 0755 "$STAGING/omg" "$APP_ROOT/bin/omg"
install -m 0755 "$ROOT/bin/opensurge-install-config" "$APP_ROOT/bin/opensurge-install-config"
install -m 0755 "$ROOT/bin/opensurge-network" "$APP_ROOT/bin/opensurge-network"
install -m 0755 "$ROOT/bin/opensurge-control" "$APP_ROOT/share/opensurge-control"
install -m 0755 "$ROOT/bin/opensurge-helper" "$PAYLOAD/Library/PrivilegedHelperTools/com.opensurge.helper"
install -m 0644 "$CONFIG" "$APP_ROOT/share/config.yaml"
install -m 0644 "$ROOT/packaging/launchd/com.opensurge.control.plist" "$APP_ROOT/share/com.opensurge.control.plist"
install -m 0644 "$ROOT/packaging/launchd/com.opensurge.helper.plist" "$APP_ROOT/share/com.opensurge.helper.plist"
install -m 0755 "$ROOT/scripts/repair-helper.sh" "$APP_ROOT/share/repair-helper.sh"
install -m 0644 "$ROOT/packaging/pkg-scripts/installer-services.sh" "$APP_ROOT/share/installer-services.sh"
install -m 0755 "$ROOT/scripts/uninstall-gui.sh" "$APP_ROOT/share/uninstall-gui.sh"
install -m 0644 "$ROOT/LICENSE" "$LICENSE_ROOT/GPL-3.0.txt"
install -m 0644 "$ROOT/third_party/licenses/dnsmasq-COPYING" "$LICENSE_ROOT/GPL-2.0.txt"
install -m 0644 "$ROOT/third_party/licenses/Apache-2.0.txt" "$LICENSE_ROOT/Apache-2.0.txt"
install -m 0644 "$ROOT/third_party/licenses/yaml-v3-LICENSE" "$LICENSE_ROOT/yaml-v3-LICENSE"
install -m 0644 "$ROOT/third_party/licenses/bbolt-MIT.txt" "$LICENSE_ROOT/bbolt-MIT.txt"
install -m 0644 "$ROOT/third_party/licenses/react-MIT.txt" "$LICENSE_ROOT/react-MIT.txt"
install -m 0644 "$ROOT/third_party/licenses/wails-MIT.txt" "$LICENSE_ROOT/wails-MIT.txt"
install -m 0644 "$ROOT/THIRD_PARTY_NOTICES.md" "$LICENSE_ROOT/THIRD_PARTY_NOTICES.md"
ditto --norsrc --noextattr "$ROOT/bin/OpenSurge.app" "$PAYLOAD/Applications/OpenSurge.app"
xattr -cr "$PAYLOAD"

for executable in \
  "$PAYLOAD/Applications/OpenSurge.app/Contents/MacOS/OpenSurgeDesktop" \
  "$PKG_SCRIPTS/omg-recovery" \
  "$APP_ROOT/bin/omg" \
  "$APP_ROOT/bin/opensurge-install-config" \
  "$APP_ROOT/bin/opensurge-network" \
  "$APP_ROOT/share/opensurge-control" \
  "$PAYLOAD/Library/PrivilegedHelperTools/com.opensurge.helper" \
  "$APP_ROOT/bin/mihomo" \
  "$APP_ROOT/bin/dnsmasq"; do
  /usr/bin/lipo "$executable" -verify_arch "$OPENSURGE_APP_ARCH" || {
    echo "packaged executable does not support $OPENSURGE_APP_ARCH: $executable" >&2
    exit 1
  }
done

if [[ -n "${OPENSURGE_CODESIGN_IDENTITY:-}" ]]; then
  codesign --force --options runtime --timestamp --sign "$OPENSURGE_CODESIGN_IDENTITY" "$PAYLOAD/Library/PrivilegedHelperTools/com.opensurge.helper"
  codesign --force --options runtime --timestamp --sign "$OPENSURGE_CODESIGN_IDENTITY" "$PKG_SCRIPTS/omg-recovery" "$APP_ROOT/bin/omg" "$APP_ROOT/bin/opensurge-install-config" "$APP_ROOT/bin/opensurge-network" "$APP_ROOT/share/opensurge-control"
  codesign --force --deep --options runtime --timestamp --sign "$OPENSURGE_CODESIGN_IDENTITY" "$PAYLOAD/Applications/OpenSurge.app"
fi

# Also carry the signed repair window before the payload is available.
tar -czf "$PKG_SCRIPTS/repair.tar.gz" -C "$PAYLOAD/Applications/OpenSurge.app/Contents/Helpers" "OpenSurge Repair.app"

PKG_ARGS=(
  --root "$PAYLOAD"
  --component-plist "$ROOT/packaging/gui-components.plist"
  --scripts "$PKG_SCRIPTS"
  --identifier com.opensurge.installer
  --version "$VERSION"
  --install-location /
)
if [[ -n "${OPENSURGE_INSTALLER_IDENTITY:-}" ]]; then PKG_ARGS+=(--sign "$OPENSURGE_INSTALLER_IDENTITY"); fi
pkgbuild "${PKG_ARGS[@]}" "$OUTPUT"
echo "$OUTPUT"
