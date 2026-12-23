#!/usr/bin/env bash
# Sourced by both PKG scripts. Never override launchd policy or log a full
# launchctl dump (it can include environment variables and unrelated jobs).

# No matching record in a valid list means launchd's default applies. Never
# treat a failed or unrecognizable query as confirmation that enable worked.
opensurge_override() {
  local target="$1" overrides
  overrides="$(/bin/launchctl print-disabled "${target%/*}" 2>/dev/null)" || return 1
  awk -v label="\"${target##*/}\"" '
    /^[[:space:]]*disabled services = \{/ { list=1 }
    list && /^[[:space:]]*}/ { complete=1 }
    $1 == label {
      if (seen++ || $2 != "=>") invalid=1
      else if ($3 == "disabled" || $3 == "true") state="disabled"
      else if ($3 == "enabled" || $3 == "false") state="enabled"
      else invalid=1
    }
    END {
      if (invalid || (!seen && !complete)) exit 1
      print (seen ? state : "default")
    }
  ' <<<"$overrides"
}

opensurge_check_enabled() {
  local target="$1" state
  if ! state="$(opensurge_override "$target")"; then
    echo "OpenSurge: $target cannot query disabled services; will verify registration directly." >&2
    return 0
  fi
  if [[ "$state" == disabled ]]; then
    REPAIR_STEP=disabled
    echo "OpenSurge: $target is disabled. Use Installation Repair to authorize enabling it, or review System Settings > General > Login Items & Extensions. Then retry the package." >&2
    return 1
  fi
}

# A missing service is normal for a fresh installation. Permission errors
# and missing domains are not proof that an old job has gone away.
opensurge_read_job() {
  local target="$1" job result
  if job="$(/bin/launchctl print "$target" 2>/dev/null)"; then
    printf '%s\n' "$job"
  else
    result=$?
    case "$result" in
      113|3) return 0 ;; # service not found / ESRCH
      *) echo "OpenSurge: $target launchctl print failed (exit $result). Check the login session and permissions." >&2
         return 1 ;;
    esac
  fi
}

# Inspect only the job's own fields, never paths embedded in arguments.
opensurge_job_field() {
  awk -v key="$1" '$1 == key && $2 == "=" { sub(/^[[:space:]]*[^[:space:]]+[[:space:]]+=[[:space:]]+/, ""); print; exit }'
}

opensurge_verify_job() {
  local target="$1" plist="$2" binary="$3" job="$4"
  if [[ "$(opensurge_job_field path <<<"$job")" != "$plist" ||
        "$(opensurge_job_field program <<<"$job")" != "$binary" ]]; then
    REPAIR_STEP=conflict
    echo "OpenSurge: $target registration conflict; cannot verify expected plist and program. Inspect launchctl print $target." >&2
    return 1
  fi
}

opensurge_preflight_job() {
  REPAIR_JOB="${1##*.}"
  REPAIR_STEP=preflight
  local target="$1" job
  opensurge_check_enabled "$target" || return 1
  job="$(opensurge_read_job "$target")" || return 1
  if [[ -n "$job" ]]; then
    opensurge_verify_job "$@" "$job" || return 1
  fi
}

opensurge_wait_unregistered() {
  REPAIR_STEP=bootout
  REPAIR_JOB="${1##*.}"
  local target="$1" attempt job
  for attempt in {1..20}; do
    job="$(opensurge_read_job "$target")" || return 1
    if [[ -z "$job" ]]; then
      return 0
    fi
    sleep 0.25
  done
  echo "OpenSurge: $target bootout timed out; service is still registered." >&2
  return 1
}

# A stale socket file, stale control-endpoint.json or another process listening
# on the default port is not proof that the launchd job became ready.
opensurge_listening() {
  local target="$1" pid="$2" socket="/var/run/opensurge/helper.sock"
  [[ "$pid" =~ ^[1-9][0-9]*$ ]] || return 1
  if [[ "$target" == system/com.opensurge.helper ]]; then
    /usr/sbin/lsof -nP -a -p "$pid" -U -Fn 2>/dev/null |
      grep -Fx -e "n$socket" -e "n/private$socket" >/dev/null
  else
    /usr/sbin/lsof -nP -a -p "$pid" -iTCP@127.0.0.1:61767 -sTCP:LISTEN -Fn 2>/dev/null |
      grep -Fx 'n127.0.0.1:61767' >/dev/null
  fi
}

opensurge_wait_ready() {
  REPAIR_STEP=readiness
  local target="$1" plist="$2" binary="$3" attempt job pid last_exit
  for attempt in {1..40}; do
    job="$(opensurge_read_job "$target")" || return 1
    if [[ -n "$job" ]]; then
      opensurge_verify_job "$target" "$plist" "$binary" "$job" || return 1
      pid="$(opensurge_job_field pid <<<"$job")"
      if opensurge_listening "$target" "$pid"; then
        echo "OpenSurge: $target ready (pid $pid)."
        return 0
      fi
    fi
    sleep 0.5
  done
  last_exit="$(awk '/^[[:space:]]*last exit code = [0-9]+$/ {print $NF; exit}' <<<"$job")"
  echo "OpenSurge: $target readiness timed out (last exit code: ${last_exit:-unknown}). Check $4." >&2
  return 1
}

opensurge_register_job() {
  REPAIR_JOB="${1##*.}"
  REPAIR_STEP=validation
  local target="$1" plist="$2" binary="$3" job attempt result
  if [[ ! -x "$binary" || ! -f "$binary" ]] ||
     ! /usr/bin/plutil -lint -s "$plist" ||
     [[ "$(/usr/bin/plutil -extract Label raw "$plist")" != "${target##*/}" ||
        "$(/usr/bin/plutil -extract ProgramArguments.0 raw "$plist")" != "$binary" ]]; then
    echo "OpenSurge: $target invalid service plist or executable. Reinstall from a verified package." >&2
    return 1
  fi

  opensurge_check_enabled "$target" || return 1
  job="$(opensurge_read_job "$target")" || return 1
  if [[ -n "$job" ]]; then
    opensurge_verify_job "$target" "$plist" "$binary" "$job" || return 1
    if [[ "${5:-}" == repair ]]; then
      # Never unload a running service from the standalone repair window.
      if [[ -z "$(opensurge_job_field pid <<<"$job")" ]]; then
        /bin/launchctl kickstart "$target" || return 1
      fi
      opensurge_wait_ready "$@"
      return
    fi
    /bin/launchctl bootout "$target" || echo "OpenSurge: $target bootout returned $?; checking removal." >&2
    opensurge_wait_unregistered "$target" || return 1
  fi

  REPAIR_STEP=bootstrap
  for attempt in 1 2 3; do
    echo "OpenSurge: $target bootstrap attempt $attempt/3."
    if /bin/launchctl bootstrap "${target%/*}" "$plist"; then
      break
    else
      result=$?
    fi
    echo "OpenSurge: $target bootstrap failed (exit $result)." >&2
    opensurge_check_enabled "$target" || return "$result"
    # A concurrent registration may have won. Only accept it after the same
    # identity and listener checks as a successful bootstrap.
    job="$(opensurge_read_job "$target")" || return "$result"
    if [[ -n "$job" ]]; then
      break
    fi
    if [[ "$result" != 5 || "$attempt" == 3 ]]; then
      echo "OpenSurge: $target registration failed. Check background permissions and launchd logs for ${target##*/}." >&2
      return "$result"
    fi
    sleep "$attempt"
  done
  opensurge_wait_ready "$@"
}
