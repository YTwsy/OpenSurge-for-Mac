#!/bin/bash
# Installed helper registration only. Enabling requires separate consent. Inputs
# are fixed, root-owned system paths. Never consume console-user data here.
set -euo pipefail
export PATH=/usr/bin:/bin:/usr/sbin:/sbin
[[ "$EUID" == 0 && "$#" == 0 ]] || exit 1
ROOT="/Library/Application Support/OpenSurge"
SHARE="$ROOT/share"
BIN=/Library/PrivilegedHelperTools/com.opensurge.helper
PLIST=/Library/LaunchDaemons/com.opensurge.helper.plist
for path in "$ROOT" "$SHARE" "$SHARE/installer-services.sh" "$SHARE/com.opensurge.helper.plist" "$BIN"; do
  [[ ! -L "$path" && -O "$path" ]] || exit 1
  mode="$(/usr/bin/stat -f %Lp "$path")"
  (( (8#$mode & 0022) == 0 )) || exit 1
done
[[ -x "$BIN" && -f "$ROOT/config.yaml" ]] || exit 1
source "$SHARE/installer-services.sh"
opensurge_preflight_job system/com.opensurge.helper "$PLIST" "$BIN"
install -d -o root -g admin -m 0750 /Library/Logs/OpenSurge /var/run/opensurge
install -o root -g wheel -m 0644 "$SHARE/com.opensurge.helper.plist" "$PLIST"
opensurge_register_job system/com.opensurge.helper "$PLIST" "$BIN" /Library/Logs/OpenSurge/helper-error.log repair
