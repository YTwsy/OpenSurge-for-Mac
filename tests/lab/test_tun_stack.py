"""Run with make lab-unit-test. No VM, privileged listener or network takeover."""
from contextlib import redirect_stdout
from io import StringIO
import json
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import tun_probe
import tun_stack

LAB = Path(__file__).resolve().parent


class StackEvidence(unittest.TestCase):
    def setUp(self):
        root = tempfile.TemporaryDirectory()
        self.addCleanup(root.cleanup)
        self.path = Path(root.name) / 'tun-stack.jsonl'
        self.path.touch()
        self.status = dict(gateway='running', tun='ready', tun_stack='MiXeD', secret='private')
        self.state = dict(pid_mihomo=41, mihomo_process_fingerprint='a' * 64, extra='private')

    def record(self, phase='start', stack='mixed'):
        tun_stack.record(stack, phase, self.status, self.state, self.path)

    def test_normalizes_stack_and_omits_sensitive_input(self):
        self.status['tun_stack'] = 'gVisor'
        self.record(stack='gvisor')
        row = json.loads(self.path.read_text())
        self.assertEqual((row['requested'], row['actual']), ('gvisor', 'gvisor'))
        self.assertNotIn('private', self.path.read_text())

    def test_rejects_mismatches_and_inactive_or_missing_stack(self):
        for changes in [dict(tun_stack='gVisor'), dict(tun='unknown'), dict(gateway='degraded'),
                        dict(tun_stack=''), dict(tun_stack='private')]:
            with self.subTest(changes=changes), self.assertRaises(ValueError):
                with patch.dict(self.status, changes):
                    self.record()
        self.assertNotIn('private', self.path.read_text())

    def test_checks_fingerprint_even_if_pid_reused(self):
        self.record()
        self.record('before-reload')
        self.state['mihomo_process_fingerprint'] = 'b' * 64
        self.record('after-reload')
        self.record('before-restart')
        self.state['pid_mihomo'] = 47
        self.record('after-restart')
        self.state['mihomo_process_fingerprint'] = 'c' * 64
        with self.assertRaisesRegex(ValueError, 'identity'):
            self.record('finish')

    def test_rendered_config_and_preflight(self):
        script = (LAB / 'lab.sh').read_text()
        # Extract the runner before dispatch. Never source machine-local proxy settings.
        functions = script[:script.index('case "${1:-}" in\n  check)')]
        self.assertIn('if [[ -f "$PROXY_ENV" ]]', functions)
        functions = functions.replace('if [[ -f "$PROXY_ENV" ]]', 'if false')
        functions = functions.replace('/sbin/ifconfig', 'fake_ifconfig')
        functions += '''
STATE_DIR="$2"
CONFIG_TEMPLATE="$3/config.yaml.tmpl"
CONFIG="$2/config.yaml"
OMG_LAB_MIHOMO_BINARY=/bin/sh
LAB_MIHOMO_PROFILE=""
dnsmasq() { :; }
lab_interface() { echo bridge1; }
upstream_interface() { echo en0; }
fake_ifconfig() { echo "member: vmenet1 inet $LAN_IP "; }
require_unique_lab_ip() { :; }
write_config "$4"
cat "$CONFIG"
'''
        # Linux limits the size of a single argv entry. Run the extracted
        # fixture as a script instead of passing the entire Lab runner to -c.
        runner = self.path.parent / 'render-config.sh'
        runner.write_text(functions)
        for requested, mode in [('', 'tun'), ('mixed', 'ipv6'), ('gvisor', 'ipv6-same-wifi'),
                                ('gvisor', 'ipv6-same-lan'), ('invalid', 'tun')]:
            with self.subTest(stack=requested, mode=mode):
                result = subprocess.run(
                    ['/bin/bash', str(runner), 'test-tun',
                     str(self.path.parent), str(LAB), mode],
                    env={'OMG_LAB_TUN_STACK': requested, 'LC_ALL': 'C'},
                    capture_output=True, text=True, timeout=10)
                if requested == 'invalid':
                    self.assertEqual(result.returncode, 2)
                    self.assertIn('OMG_LAB_TUN_STACK', result.stderr)
                else:
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertIn('tun_stack: "' + (requested or 'mixed') + '"', result.stdout)
                    self.assertNotIn('__TUN_STACK__', result.stdout)


class ControlledTraffic(unittest.TestCase):
    def test_live_flow_requires_main_tun_and_exact_guest_connection(self):
        meta = dict(type='Tun', inboundName='DEFAULT-TUN', network='tcp', dnsMode='fake-ip',
                    sourceIP='192.168.50.102', sourcePort='45678', host='target.test',
                    destinationPort='443', processPath='private')
        flows = [dict(metadata=meta, chains=['lab-http-only', 'device/client/default'])]
        args = (flows, '192.168.50.102', 45678, 'target.test', 443, 'proxy')
        self.assertNotIn('private', str(tun_probe.match_tun_flow(*args)))
        for changes in [dict(type='HTTP'), dict(inboundName='opensurge-ipv6'),
                        dict(sourceIP='192.168.50.101'), dict(sourcePort='45679'),
                        dict(destinationPort=444), dict(dnsMode='normal')]:
            with self.subTest(changes=changes), patch.dict(meta, changes), self.assertRaises(ValueError):
                tun_probe.match_tun_flow(*args)
        with self.assertRaises(ValueError):
            tun_probe.match_tun_flow(*args[:-1], 'direct')

    def test_rejects_real_dns_or_different_mapping(self):
        with patch.object(subprocess, 'check_output', return_value='192.0.2.123\n'):
            with self.assertRaisesRegex(ValueError, 'fake IPv4'):
                tun_probe.lookup('192.168.50.1', 'probe.test', 'tcp')
        with patch.object(tun_probe, 'lookup', side_effect=['198.18.1.1', '198.18.1.2']):
            with self.assertRaisesRegex(ValueError, 'DNS mappings differ'):
                tun_probe.guest('192.168.50.1', '192.168.50.102', 'probe.test', 443, 'proxy', 'same_lan')

    def test_loopback_http_and_udp_integrity(self):
        bind = ('127.0.0.1', 0)
        with tun_probe.serve(tun_probe.http.server.ThreadingHTTPServer(bind, tun_probe.Origin)) as origin:
            with tun_probe.serve(tun_probe.socketserver.UDPServer(origin.server_address, tun_probe.Digest)):
                origin.source, origin.port = origin.server_address
                origin.host, origin.mode = 'probe.test', 'direct'
                out = StringIO()
                route = '127.0.0.1 via 192.168.50.1 dev omg0 src 127.0.0.1\n'
                with patch.object(tun_probe, 'lookup', return_value='127.0.0.1'), \
                     patch.object(subprocess, 'check_output', return_value=route), \
                     patch.object(tun_probe, 'live_connections', return_value=[]), \
                     patch.object(tun_probe, 'match_tun_flow', return_value={'type': 'Tun'}), \
                     redirect_stdout(out):
                    tun_probe.guest('192.168.50.1', origin.source, origin.host, str(origin.port), origin.mode, 'same_lan')
        result = json.loads(out.getvalue())
        self.assertEqual(result['udp_verified_bytes'], [64, 3256] + [64] * 20)
        self.assertEqual(len(result['udp_ms']), 20)
        self.assertEqual(len(result['http_ms']), 10)
        self.assertEqual(len(result['download_mbps']), 3)
        self.assertEqual(len(result['upload_mbps']), 3)
        self.assertGreater(result['four_downloads_mbps'], 0)

    def test_darwin_cpu_time_and_memory(self):
        with patch.object(subprocess, 'check_output', return_value='1:02.25 38912'):
            self.assertEqual(tun_probe.sample_core(42), (62.25, 38912))


if __name__ == '__main__':
    unittest.main(verbosity=2)
