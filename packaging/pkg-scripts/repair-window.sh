#!/usr/bin/env bash
# PackageKit owns its scripts directory and may remove it immediately on exit.
# Stream the signed standalone app into a private temporary directory as the
# console user. Never run a GUI, write into a home directory or wait for a
# decision as root. Keep the installer failure status even if no UI is allowed.
opensurge_install_exit() {
  local result="$1" stage="$2" uid
  trap - EXIT
  if [[ "$result" != 0 && -s "$SCRIPT_DIR/repair.tar.gz" ]]; then
    echo "OpenSurge: $stage failed ($result). Opening Installation Repair. You can also choose OpenSurge > Installation Repair in the installed app." >&2
    uid="$(id -u "$CONSOLE_USER")" || exit "$result"
    if [[ "$uid" =~ ^[1-9][0-9]*$ ]]; then
      /bin/launchctl asuser "$uid" /usr/bin/sudo -n -H -u "#$uid" /bin/bash -c '
        set -eu
        umask 077
        tmp="$(/usr/bin/getconf DARWIN_USER_TEMP_DIR)"
        dir="$(/usr/bin/mktemp -d "${tmp%/}/opensurge-repair.XXXXXXXX")"
        /usr/bin/tar -xzf - -C "$dir"
        /usr/bin/open -n "$dir/OpenSurge Repair.app" --args --stage "$1" --code "$2" --step "$3" --job "$4"
      ' opensurge-repair "$stage" "$result" "${REPAIR_STEP:-files}" "${REPAIR_JOB:-none}" < "$SCRIPT_DIR/repair.tar.gz" ||
        echo "OpenSurge: could not open Installation Repair in the console session." >&2
    fi
  fi
  exit "$result"
}
