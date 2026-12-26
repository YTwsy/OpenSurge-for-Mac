#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SOURCE_ARCHIVE_OVERRIDE="${OPENSURGE_MIHOMO_SOURCE_ARCHIVE:-}"
SOURCE_ARCHIVE="${SOURCE_ARCHIVE_OVERRIDE:-$ROOT/runtime/release-tools/cache/mihomo-1.19.35-source.tar.gz}"
SOURCE_SHA256=d30a404516000f336457e2e06af3b810b9296795e8ec5ff108da38fbb18b5715
SOURCE_URL=https://github.com/MetaCubeX/mihomo/archive/af0c8cd6fe314e01cad8bb6bfbe3df717262a1a0.tar.gz
OUTPUT="${OPENSURGE_MIHOMO_OUTPUT:-$ROOT/bin/mihomo}"
TARGET_ARCH="${OPENSURGE_MIHOMO_ARCH:-$(uname -m)}"
VERSION="${OPENSURGE_MIHOMO_VERSION:-1.19.35-opensurge.2}"
SING_TUN_MODULE=github.com/metacubex/sing-tun
SING_TUN_VERSION=v0.4.30
GO_BIN="${GO_BIN:-$(command -v go || true)}"
CACHE_DIR="${OPENSURGE_MIHOMO_CACHE_DIR:-$ROOT/runtime/release-tools/cache/mihomo-builds}"
CACHE_HELPER="$ROOT/scripts/mihomo-build-cache.py"
# Build the pinned module independently of a caller's Go workspace.
export GOWORK=off

[[ -x "$GO_BIN" ]] || { echo "Go toolchain not found" >&2; exit 1; }
absolute_path() { python3 -c 'import os,sys; print(os.path.abspath(sys.argv[1]))' "$1"; }
# Keep caller-relative paths valid after entering the extracted source module.
SOURCE_ARCHIVE="$(absolute_path "$SOURCE_ARCHIVE")"
OUTPUT="$(absolute_path "$OUTPUT")"
CACHE_DIR="$(absolute_path "$CACHE_DIR")"
GO_BIN="$(absolute_path "$GO_BIN")"
case "$TARGET_ARCH" in
  arm64) GO_ARCH=arm64 ;;
  x86_64|amd64) GO_ARCH=amd64 ;;
  *) echo "unsupported mihomo architecture: $TARGET_ARCH" >&2; exit 1 ;;
esac

source_archive_valid() {
  [[ -f "$SOURCE_ARCHIVE" ]] && printf '%s  %s\n' "$SOURCE_SHA256" "$SOURCE_ARCHIVE" | shasum -a 256 --check --status
}

if ! source_archive_valid; then
  if [[ -n "$SOURCE_ARCHIVE_OVERRIDE" ]]; then
    echo "explicit mihomo source archive is missing or does not match the pinned SHA-256: $SOURCE_ARCHIVE" >&2
    exit 1
  fi
  command -v curl >/dev/null 2>&1 || { echo "curl is required to download the pinned mihomo source" >&2; exit 1; }
  mkdir -p "$(dirname "$SOURCE_ARCHIVE")"
  curl --fail --location --silent --show-error --retry 3 \
    --connect-timeout 15 --max-time 1200 "$SOURCE_URL" -o "$SOURCE_ARCHIVE"
  source_archive_valid || { echo "downloaded mihomo source does not match the pinned SHA-256" >&2; exit 1; }
fi

work_dir="$(mktemp -d "${TMPDIR:-/private/tmp}/opensurge-mihomo.XXXXXX")"
trap 'rm -rf "$work_dir"' EXIT
tar -xzf "$SOURCE_ARCHIVE" -C "$work_dir" --strip-components=1
# Resolve the effective toolchain in the upstream module on both cache hits
# and misses, including Go's automatic toolchain selection.
cd "$work_dir"
describe_inputs() {
  python3 "$CACHE_HELPER" describe --root "$ROOT" --source "$SOURCE_ARCHIVE" \
    --go "$GO_BIN" --arch "$GO_ARCH" --version "$VERSION"
}
describe_inputs > "$work_dir/inputs.json"
if python3 "$CACHE_HELPER" restore --manifest "$work_dir/inputs.json" \
  --cache "$CACHE_DIR" --output "$OUTPUT"; then
  exit 0
fi
echo "No matching verified mihomo cache; rebuilding from current inputs"
patch -d "$work_dir" -p1 <"$ROOT/patches/mihomo/0001-opensurge-packet-listener.patch"
patch -d "$work_dir" -p1 <"$ROOT/patches/mihomo/0003-group-member-providers.patch"
cp -R "$ROOT/patches/mihomo/overlay/listener" "$work_dir/"
cp "$ROOT/patches/mihomo/overlay/config/opensurge_ipv6_test.go" "$work_dir/config/"
mkdir -p "$(dirname "$OUTPUT")"

# Local replacements bypass go.sum verification. Match the module selected by
# the pinned upstream archive, then verify the cached contents before copying.
expected_module=$(awk -v m="$SING_TUN_MODULE" -v v="$SING_TUN_VERSION" '$1 == m && $2 == v { print $1, $2, $3 }' go.sum)
"$GO_BIN" mod download "$SING_TUN_MODULE"
selected_module=$("$GO_BIN" list -m -f '{{.Path}} {{.Version}} {{.Sum}}' "$SING_TUN_MODULE")
[[ -n "$expected_module" && "$selected_module" == "$expected_module" ]] || {
  echo "sing-tun module does not match the pinned version and checksum" >&2
  exit 1
}
"$GO_BIN" mod verify
sing_tun_source=$("$GO_BIN" list -m -f '{{.Dir}}' "$SING_TUN_MODULE")
cp -R "$sing_tun_source" opensurge-sing-tun
chmod -R u+w opensurge-sing-tun
patch -d opensurge-sing-tun -p1 <"$ROOT/patches/mihomo/0002-sing-tun-validate-packet-input.patch"
"$GO_BIN" mod edit "-replace=$SING_TUN_MODULE@$SING_TUN_VERSION=./opensurge-sing-tun"

build_output="$work_dir/mihomo-opensurge"

# Run against the replacement in the same module graph and build tags as mihomo.
"$GO_BIN" test -tags with_gvisor "$SING_TUN_MODULE" -run '^TestOpenSurgePacketValidation' -count=1
"$GO_BIN" test -tags with_gvisor ./config -run '^TestOpenSurgeIPv6WithoutNativeUplink$' -count=1
GOOS=darwin GOARCH="$GO_ARCH" CGO_ENABLED=0 \
  "$GO_BIN" build -tags with_gvisor -trimpath \
  -ldflags "-X github.com/metacubex/mihomo/constant.Version=$VERSION -w -s -buildid=" \
  -o "$build_output" .
[[ -x "$build_output" ]] || { echo "Go build completed without producing an executable" >&2; exit 1; }
describe_inputs > "$work_dir/inputs-after.json"
cmp -s "$work_dir/inputs.json" "$work_dir/inputs-after.json" || {
  echo "mihomo build inputs changed during compilation; refusing to cache or publish" >&2
  exit 1
}
python3 "$CACHE_HELPER" publish --manifest "$work_dir/inputs.json" \
  --cache "$CACHE_DIR" --binary "$build_output" --output "$OUTPUT"

echo "Built OpenSurge mihomo $VERSION for $TARGET_ARCH: $OUTPUT"
