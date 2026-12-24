#!/bin/bash
# Always run as the console user. Standard output of "check" is a small set
# of enums and exit codes, never raw launchd, lsof or application output.
set -euo pipefail
export PATH=/usr/bin:/bin:/usr/sbin:/sbin
[[ "$EUID" != 0 ]] || exit 1
source "$(dirname "$0")/installer-services.sh"
ROOT="/Library/Application Support/OpenSurge"
USER_ROOT="$HOME/Library/Application Support/OpenSurge"
CONTROL="$USER_ROOT/bin/opensurge-control"
AGENT="$HOME/Library/LaunchAgents/com.opensurge.control.plist"
TARGET="gui/$UID/com.opensurge.control"

probe() {
  local target="$1" plist="$2" binary="$3" job pid last override
  if ! override="$(opensurge_override "$target")"; then echo unknown; return; fi
  if ! job="$(opensurge_read_job "$target")"; then echo unknown; return; fi
  if [[ -n "$job" ]]; then
    if ! opensurge_verify_job "$target" "$plist" "$binary" "$job"; then echo conflict; return; fi
  fi
  # A disabled label can still belong to a conflicting registered service.
  if [[ "$override" == disabled ]]; then echo disabled; return; fi
  if [[ -n "$job" ]]; then
    pid="$(opensurge_job_field pid <<<"$job")"
    last="$(awk '/^[[:space:]]*last exit code = [0-9]+$/ {print $NF; exit}' <<<"$job")"
    if [[ -n "$last" ]]; then echo "${target##*.}Exit=$last" >&3; fi
    if [[ "$pid" =~ ^[1-9][0-9]*$ ]]; then
      if [[ "$target" == "$TARGET" ]]; then
        if opensurge_listening "$target" "$pid"; then echo ready; return; fi
      elif /usr/bin/nc -w 1 -U /var/run/opensurge/helper.sock </dev/null >/dev/null 2>&1; then
        echo ready; return
      fi
    fi
  fi
  if [[ "$target" == "$TARGET" ]] && /usr/bin/nc -z -G 1 127.0.0.1 61767 >/dev/null 2>&1; then
    echo occupied
  elif [[ -n "${pid:-}" ]]; then echo unresponsive
  elif [[ -n "$job" ]]; then echo stopped
  elif [[ ! -x "$binary" || ! -f "$plist" ]]; then echo missing
  else echo unloaded
  fi
}

case "${1:-}" in
  check)
    exec 3>&1
    echo "helper=$(probe system/com.opensurge.helper /Library/LaunchDaemons/com.opensurge.helper.plist /Library/PrivilegedHelperTools/com.opensurge.helper)"
    echo "control=$(probe "$TARGET" "$AGENT" "$CONTROL")"
    if [[ -f "$ROOT/config.yaml" && -x "$ROOT/share/opensurge-control" &&
          -f "$ROOT/share/com.opensurge.control.plist" && -x /Library/PrivilegedHelperTools/com.opensurge.helper ]]; then
      echo files=present
    fi
    ;;
  control)
    # No user paths are ever written by an elevated repair command.
    [[ -f "$ROOT/config.yaml" && -x "$ROOT/share/opensurge-control" ]] || exit 1
    opensurge_preflight_job "$TARGET" "$AGENT" "$CONTROL"
    state="$(probe "$TARGET" "$AGENT" "$CONTROL" 3>/dev/null)"
    case "$state" in
      ready) exit 0 ;;
      stopped|unloaded|missing) ;;
      *) exit 1 ;;
    esac
    mkdir -p "$USER_ROOT/bin" "$USER_ROOT/logs" "$HOME/Library/LaunchAgents"
    install -m 0755 "$ROOT/share/opensurge-control" "$CONTROL"
    install -m 0644 "$ROOT/share/com.opensurge.control.plist" "$AGENT"
    /usr/bin/plutil -replace ProgramArguments.0 -string "$CONTROL" "$AGENT"
    /usr/bin/plutil -replace ProgramArguments.2 -string "$ROOT/config.yaml" "$AGENT"
    /usr/bin/plutil -replace StandardOutPath -string "$USER_ROOT/logs/control.log" "$AGENT"
    /usr/bin/plutil -replace StandardErrorPath -string "$USER_ROOT/logs/control-error.log" "$AGENT"
    opensurge_register_job "$TARGET" "$AGENT" "$CONTROL" "$USER_ROOT/logs/control-error.log" repair
    ;;
  *) exit 64 ;;
esac
