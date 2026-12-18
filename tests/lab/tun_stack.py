"""Validate live CLI TUN status, retaining only the stack and process identity."""
import json
from pathlib import Path
import re
import sys


def record(requested, phase, status, state, evidence):
    # CLI status obtains both readiness and the parsed stack from /configs.
    actual = str(status.get('tun_stack', '')).lower()
    pid = state.get('pid_mihomo')
    fingerprint = state.get('mihomo_process_fingerprint', '')
    if type(pid) is not int or pid <= 0 or not re.fullmatch('[a-f0-9]{64}', fingerprint):
        raise ValueError('missing Mihomo process identity')
    previous = evidence.read_text().splitlines()
    changed = False
    if previous:
        last = json.loads(previous[-1])
        changed = (pid, fingerprint) != (last['pid'], last['fingerprint'])
    ready = status.get('tun') == 'ready' and status.get('gateway') == 'running'
    sample = dict(phase=phase, requested=requested, ready=ready, pid=pid,
                  fingerprint=fingerprint, process_changed=changed,
                  actual=actual if actual in ('mixed', 'gvisor', 'system') else 'unknown')
    with evidence.open('a') as stream:
        print(json.dumps(sample), file=stream)
    if not ready or actual != requested:
        raise ValueError(f"TUN must be ready with {requested}, observed {sample['actual']} ready={ready}")
    if changed != (phase in ('after-reload', 'after-restart')):
        raise ValueError(f'unexpected Mihomo process identity at {phase}, changed={changed}')


if __name__ == '__main__':
    expected, label, state_path, output = sys.argv[1:]
    try:
        record(expected, label, json.load(sys.stdin), json.loads(Path(state_path).read_text()), Path(output))
    except ValueError as error:
        sys.exit(str(error))
