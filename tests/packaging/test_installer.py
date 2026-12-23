#!/usr/bin/env python3
"""Run installer scripts in a disposable filesystem with fake system commands.

This verifies script ordering and file retention, not launchd, authorization,
PackageKit, SMAppService or host networking. No root privileges are used.
"""
import json
import os
import pathlib
import plistlib
import shutil
import subprocess
import sys
import tempfile
import unittest

REPO = pathlib.Path(__file__).resolve().parents[2]
SHIM = r'''
import json, os, pathlib, subprocess, sys
name, args = pathlib.Path(sys.argv[0]).name, sys.argv[1:]
with open(os.environ['FIXTURE_LOG'], 'a') as output:
    output.write(json.dumps([name, *args]) + '\n')
if name == 'id':
    print('staff admin' if args[0] == '-Gn' else ('501' if len(args) > 1 else '0'))
elif name == 'stat':
    print('tester')
elif name == 'dscl':
    print('NFSHomeDirectory: ' + os.environ['FIXTURE_HOME'])
elif name == 'pgrep':
    sys.exit(1)
elif name in ('ps', 'chown', 'pmset', 'pkgutil'):
    pass
elif name == 'kill':
    raise SystemExit('unexpected process signal in filesystem fixture')
elif name == 'install':
    filtered = []
    while args:
        item = args.pop(0)
        if item in ('-o', '-g'):
            args.pop(0)
        else:
            filtered.append(item)
    sys.exit(subprocess.call(['/usr/bin/install', *filtered]))
elif name == 'opensurge-install-config':
    if '--output' in args:
        pathlib.Path(args[args.index('--output') + 1]).write_text('fixture: first-install\n')
elif name == 'omg':
    print(json.dumps({'gateway': os.environ.get('FIXTURE_GATEWAY', 'stopped')}))
elif name == 'omg-recovery':
    key = 'FIXTURE_CHECK_EXIT' if args[0] == 'upgrade-check' else 'FIXTURE_STOP_EXIT'
    sys.exit(int(os.environ.get(key, '0')))
else:
    raise SystemExit('unexpected command: ' + name)
'''


class InstallerScripts(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix='opensurge-installer-contract-')
        self.addCleanup(self.temp.cleanup)
        self.root = pathlib.Path(self.temp.name).resolve()
        self.fs = self.root / 'fs'
        self.home = self.fs / 'Users/Test User'
        self.system = self.fs / 'Library/Application Support/OpenSurge'
        self.user = self.home / 'Library/Application Support/OpenSurge'
        self.scripts = self.root / 'scripts'
        self.bin = self.root / 'commands'
        self.log = self.root / 'commands.jsonl'
        self.env = dict(os.environ, FIXTURE_FS=str(self.fs),
                        PATH=f'{self.bin}:/usr/bin:/bin:/usr/sbin:/sbin',
                        FIXTURE_LOG=str(self.log), FIXTURE_HOME=str(self.home))
        # Do not inherit shell-startup hooks from the caller.
        self.env.pop('BASH_ENV', None)
        self.env.pop('ENV', None)
        self.scripts.mkdir()
        self.bin.mkdir()
        for name in ('id', 'stat', 'dscl', 'pgrep', 'ps', 'chown',
                     'pmset', 'pkgutil', 'kill', 'install', 'omg', 'omg-recovery',
                     'opensurge-install-config'):
            self.write(self.bin / name, f'#!{sys.executable}\n' + SHIM, executable=True)
        launchd = pathlib.Path(__file__).with_name('fixture-launchd.sh').read_text()
        for name in ('launchctl', 'lsof', 'sleep', 'nc'):
            self.write(self.bin / name, launchd, executable=True)
        for source in [*(REPO / 'packaging/pkg-scripts').iterdir(), REPO / 'scripts/uninstall-gui.sh',
                       REPO / 'apps/repair/services.sh', REPO / 'scripts/repair-helper.sh']:
            text = source.read_text()
            # Relocate only literal absolute install paths, never $USER_HOME paths.
            for prefix in ('/Library/', '/Applications/', '/var/run/'):
                for boundary in ('"', ' '):
                    text = text.replace(boundary + prefix, boundary + str(self.fs) + prefix)
            for command in ('/bin/launchctl', '/usr/sbin/lsof', '/bin/ps', '/bin/kill', '/usr/bin/pgrep',
                            '/usr/bin/pmset', '/usr/sbin/pkgutil'):
                text = text.replace(command, str(self.bin / pathlib.Path(command).name))
            if source.name in ('services.sh', 'repair-helper.sh'):
                text = text.replace('export PATH=/usr/bin:/bin:/usr/sbin:/sbin', '')
                text = text.replace('/usr/bin/nc', str(self.bin / 'nc')).replace('gui/$UID/', 'gui/501/')
                text = text.replace('BIN=/Library/', f'BIN={self.fs}/Library/')
                text = text.replace('PLIST=/Library/', f'PLIST={self.fs}/Library/')
            self.write(self.scripts / source.name, text, executable=True)
        shutil.copy2(self.bin / 'omg-recovery', self.scripts / 'omg-recovery')
        for directory in ('Library/LaunchDaemons', 'Library/PrivilegedHelperTools',
                          'Library/Logs/OpenSurge', 'var/run/opensurge'):
            (self.fs / directory).mkdir(parents=True, exist_ok=True)
        for directory in ('bin', 'share', 'data', 'runtime'):
            (self.system / directory).mkdir(parents=True, exist_ok=True)
        (self.user / 'bin').mkdir(parents=True)
        (self.home / 'Library/LaunchAgents').mkdir()
        for name in ('omg', 'opensurge-install-config'):
            shutil.copy2(self.bin / name, self.system / 'bin' / name)
        for name in ('com.opensurge.control.plist', 'com.opensurge.helper.plist'):
            shutil.copy2(REPO / 'packaging/launchd' / name, self.system / 'share' / name)
        helper = self.system / 'share/com.opensurge.helper.plist'
        self.write(helper, helper.read_text().replace('/Library/', f'{self.fs}/Library/'))
        self.write(self.system / 'share/config.yaml', 'fixture: example\n')
        self.write(self.system / 'share/opensurge-control', 'fixture control', executable=True)
        self.write(self.fs / 'Library/PrivilegedHelperTools/com.opensurge.helper', 'fixture helper', executable=True)
        self.write(self.system / 'config.yaml', 'fixture: existing\n')
        self.write(self.system / 'data/policies.json', 'existing policies')
        self.write(self.system / 'runtime/history', 'existing history')
        self.write(self.system / 'runtime/sleep-prevention-owned', 'owned')
        self.write(self.user / 'credentials', 'fixture-only credentials')
        self.write(self.user / 'control-endpoint.json', '{}')
        self.write(self.user / 'bin/opensurge-control', 'old control')
        self.write(self.fs / 'Library/Logs/OpenSurge/history.log', 'existing log')
        self.write(self.fs / 'Applications/OpenSurge.app/Contents/MacOS/OpenSurgeDesktop', 'new host')
        self.write(self.fs / 'Applications/OpenSurge Menu Bar.app/Contents/MacOS/OpenSurgeMenuBar', 'legacy host')

    def write(self, path, text, executable=False):
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)
        if executable:
            path.chmod(0o755)

    def run_script(self, name, *args, expected=0, **environment):
        result = subprocess.run(['/bin/bash', str(self.scripts / name), *args],
                                env=dict(self.env, **environment), text=True,
                                stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=15)
        self.output = result.stdout
        self.assertNotIn('PRIVATE_TEST_VALUE', self.output)
        self.assertEqual(result.returncode, expected, result.stdout)
        return [json.loads(line) for line in self.log.read_text().splitlines()] if self.log.exists() else []

    def test_upgrade_recovery_guard_and_cleanup_order(self):
        for stage in ('idle', 'complete', 'complete_static', 'prepared', 'applying_static',
                      'mac_static', 'router_dhcp_disabled_confirmed', 'gateway_active',
                      'client_validated', 'client_validation_skipped', 'unknown',
                      'gateway_stopped_waiting_router_dhcp', 'router_dhcp_restored'):
            self.log.write_text('')
            self.write(self.user / 'recovery.json', json.dumps({'stage': stage}))
            self.write(self.system / 'runtime/sleep-prevention-owned', 'owned')
            calls = self.run_script('preinstall')
            actions = [c for c in calls if c[0] in ('omg-recovery', 'pmset') or
                       (c[0] == 'launchctl' and c[1] not in ('print', 'print-disabled'))]
            self.assertEqual(actions, [
                ['omg-recovery', 'upgrade-check', '--config', str(self.system / 'config.yaml')],
                ['launchctl', 'bootout', 'gui/501/com.opensurge.control'],
                ['omg-recovery', 'upgrade-stop', '--config', str(self.system / 'config.yaml')],
                ['pmset', '-a', 'disablesleep', '0'],
                ['launchctl', 'bootout', 'system/com.opensurge.helper']])
            self.assertEqual((self.system / 'config.yaml').read_text(), 'fixture: existing\n')

            self.assertEqual(json.loads((self.user / 'recovery.json').read_text()), {'stage': stage})

    def test_active_dhcp_or_invalid_runtime_blocks_before_control_shutdown(self):
        calls = self.run_script('preinstall', expected=2, FIXTURE_CHECK_EXIT='1')
        self.assertEqual([c[1] for c in calls if c[0] == 'omg-recovery'], ['upgrade-check'])
        self.assertFalse(any(c[0] in ('launchctl', 'kill', 'pmset') for c in calls))

    def test_missing_config_with_runtime_is_not_a_fresh_install(self):
        (self.system / 'config.yaml').unlink()
        self.write(self.system / 'runtime/state.json', '{}')
        calls = self.run_script('preinstall', expected=2)
        self.assertFalse(any(c[0] in ('launchctl', 'kill', 'pmset') for c in calls))

    def test_keep_data_then_reinstall_preserves_interrupted_recovery(self):
        for original in ('{"stage":"prepared"}', '{"stage":"gateway_stopped_waiting_router_dhcp"}',
                         '{"stage":"gateway_active"}', '{"stage":'):
            with self.subTest(original=original):
                path = self.user / 'recovery.json'
                self.write(path, original)
                card = self.user / 'WIFI-DHCP-RECOVERY-CARD.txt'
                self.write(card, 'original network details')
                self.write(self.system / 'bin/omg', (self.bin / 'omg').read_text(), executable=True)
                self.run_script('uninstall-gui.sh', '--keep-data')
                self.assertFalse((self.system / 'bin/omg').exists())
                self.log.write_text('')
                calls = self.run_script('preinstall')
                self.assertEqual([c[1] for c in calls if c[0] == 'omg-recovery'], ['upgrade-check', 'upgrade-stop'])
                # Simulate PackageKit replacing the executable payload.
                for name in ('omg', 'opensurge-install-config'):
                    self.write(self.system / 'bin' / name, (self.bin / name).read_text(), executable=True)
                for name in ('com.opensurge.control.plist', 'com.opensurge.helper.plist'):
                    source = (REPO / 'packaging/launchd' / name).read_text()
                    self.write(self.system / 'share' / name, source.replace('/Library/', f'{self.fs}/Library/'))
                self.write(self.fs / 'Library/PrivilegedHelperTools/com.opensurge.helper', 'new helper', executable=True)
                self.write(self.system / 'share/config.yaml', 'fixture: example')
                self.write(self.system / 'share/opensurge-control', 'new control', executable=True)
                self.run_script('postinstall')
                self.assertEqual(path.read_text(), original)
                self.assertEqual(card.read_text(), 'original network details')
                self.assertEqual((self.user / 'credentials').read_text(), 'fixture-only credentials')
                self.assertEqual((self.user / 'bin/opensurge-control').read_text(), 'new control')
                self.assertEqual((self.system / 'config.yaml').read_text(), 'fixture: existing\n')

    def test_failed_gateway_cleanup_preserves_helper_and_sleep_marker(self):
        calls = self.run_script('preinstall', expected=9, FIXTURE_STOP_EXIT='9')
        self.assertFalse(any(c[0] == 'pmset' or c == ['launchctl', 'bootout', 'system/com.opensurge.helper']
                             for c in calls))
        self.assertTrue((self.system / 'runtime/sleep-prevention-owned').exists())

    def test_disabled_job_stops_upgrade_before_shutdown(self):
        for service in ('helper', 'control'):
            with self.subTest(service=service):
                calls = self.run_script('preinstall', expected=1, FIXTURE_DISABLED=service)
                self.assertIn(f'com.opensurge.{service} is disabled', self.output)
                self.assertIn('System Settings', self.output)
                self.assertTrue(all(c[1] in ('print', 'print-disabled') for c in calls if c[0] == 'launchctl'))
                self.assertFalse(any(c[0] in ('kill', 'pmset') or c[1] == 'upgrade-stop' for c in calls))
                self.assertTrue((self.system / 'runtime/sleep-prevention-owned').exists())

    def test_query_denied_does_not_mean_unregistered(self):
        calls = self.run_script('preinstall', expected=1, FIXTURE_UNREADABLE='control')
        self.assertIn('gui/501/com.opensurge.control launchctl print failed (exit 77)', self.output)
        self.assertFalse(any(c[:2] == ['launchctl', 'bootout'] for c in calls))

    def test_disabled_during_registration_stops_retries(self):
        calls = self.run_script('postinstall', expected=5, FIXTURE_DISABLE_DURING_BOOTSTRAP='helper')
        self.assertIn('system/com.opensurge.helper is disabled', self.output)
        self.assertEqual(sum(c[:2] == ['launchctl', 'bootstrap'] for c in calls), 1)
        self.assertFalse(any(c[:2] == ['launchctl', 'enable'] for c in calls))

    def test_conflicting_job_is_not_unloaded(self):
        (self.fs / 'control').touch()
        calls = self.run_script('preinstall', expected=1, FIXTURE_CONFLICT='control')
        self.assertIn('gui/501/com.opensurge.control registration conflict', self.output)
        self.assertFalse(any(c[:2] == ['launchctl', 'bootout'] for c in calls))

    def test_stuck_helper_blocks_replacement(self):
        (self.fs / 'helper').touch()
        calls = self.run_script('preinstall', expected=1, FIXTURE_STUCK='helper')
        self.assertIn('system/com.opensurge.helper bootout timed out', self.output)
        self.assertEqual(calls.count(['sleep', '0.25']), 20)

    def test_waits_for_delayed_bootout_then_retries_transient_failure(self):
        (self.fs / 'control').touch()
        calls = self.run_script('postinstall', FIXTURE_DELAY='control', FIXTURE_TRANSIENT='control')
        actions = [c[:3] for c in calls if c[0] == 'sleep' or c[:2] in
                   (['launchctl', 'bootstrap'], ['launchctl', 'bootout'])]
        self.assertEqual(actions, [
            ['launchctl', 'bootstrap', 'system'],
            ['launchctl', 'bootout', 'gui/501/com.opensurge.control'],
            ['sleep', '0.25'], ['launchctl', 'bootstrap', 'gui/501'],
            ['sleep', '1'], ['launchctl', 'bootstrap', 'gui/501']])
        self.assertIn('gui/501/com.opensurge.control ready', self.output)

    def test_permanent_bootstrap_error_is_bounded_and_preserves_data(self):
        for service, domain in [('helper', 'system'), ('control', 'gui/501')]:
            with self.subTest(service=service):
                self.log.write_text('')
                calls = self.run_script('postinstall', expected=5, FIXTURE_FAIL=service)
                self.assertEqual(sum(c[:3] == ['launchctl', 'bootstrap', domain] for c in calls), 3)
                self.assertIn(f'{domain}/com.opensurge.{service} bootstrap failed (exit 5)', self.output)
                self.assertIn('Input/output error', self.output)
                if service == 'helper':
                    self.assertFalse(any(c[:3] == ['launchctl', 'bootstrap', 'gui/501'] for c in calls))
                self.assertTrue((self.fs / 'Applications/OpenSurge Menu Bar.app').exists())
                self.assertEqual((self.system / 'config.yaml').read_text(), 'fixture: existing\n')
                self.assertEqual((self.user / 'credentials').read_text(), 'fixture-only credentials')

    def test_permission_error_is_not_retried(self):
        calls = self.run_script('postinstall', expected=77, FIXTURE_DENIED='helper')
        self.assertEqual(sum(c[:2] == ['launchctl', 'bootstrap'] for c in calls), 1)

    def test_concurrent_registration_requires_matching_job_and_listener(self):
        calls = self.run_script('postinstall', FIXTURE_RACE='control')
        self.assertEqual(sum(c[:3] == ['launchctl', 'bootstrap', 'gui/501'] for c in calls), 1)
        self.assertIn('gui/501/com.opensurge.control ready', self.output)

    def test_concurrent_wrong_program_is_not_accepted(self):
        self.run_script('postinstall', expected=1, FIXTURE_RACE='helper', FIXTURE_CONFLICT='helper')
        self.assertIn('system/com.opensurge.helper registration conflict', self.output)

    def test_stale_endpoint_does_not_mask_wrong_listener(self):
        self.write(self.user / 'control-endpoint.json', '{"pid":102,"url":"http://127.0.0.1:61767"}')
        calls = self.run_script('postinstall', expected=1, FIXTURE_NOT_READY='control')
        self.assertIn('gui/501/com.opensurge.control readiness timed out', self.output)
        self.assertIn('control-error.log', self.output)
        self.assertEqual(calls.count(['sleep', '0.5']), 40)

    def test_crashed_helper_reports_last_exit_without_starting_control(self):
        calls = self.run_script('postinstall', expected=1, FIXTURE_CRASH='helper')
        self.assertIn('system/com.opensurge.helper readiness timed out (last exit code: 78)', self.output)
        self.assertFalse(any(c[:3] == ['launchctl', 'bootstrap', 'gui/501'] for c in calls))

    def test_wrong_plist_label_fails_before_registration(self):
        plist = self.system / 'share/com.opensurge.helper.plist'
        self.write(plist, plist.read_text().replace('com.opensurge.helper', 'other', 1))
        calls = self.run_script('postinstall', expected=1)
        self.assertIn('system/com.opensurge.helper invalid service plist', self.output)
        self.assertFalse(any(c[0] == 'launchctl' for c in calls))

    def test_existing_damaged_plists_are_replaced_with_correct_modes(self):
        helper = self.fs / 'Library/LaunchDaemons/com.opensurge.helper.plist'
        control = self.home / 'Library/LaunchAgents/com.opensurge.control.plist'
        for path in (helper, control):
            self.write(path, 'damaged')
            path.chmod(0o666)
        self.run_script('postinstall')
        for path in (helper, control):
            self.assertEqual(plistlib.loads(path.read_bytes())['Label'], path.stem)
            self.assertEqual(path.stat().st_mode & 0o777, 0o644)

    def test_failure_handoff_keeps_original_code_and_identifies_service(self):
        self.write(self.scripts / 'repair.tar.gz', 'fake')
        calls = self.run_script('postinstall', expected=5, FIXTURE_FAIL='helper')
        self.assertIn(['repair-ui', 'postinstall', '5', 'bootstrap', 'helper'], calls)
        self.assertIn('could not open Installation Repair', self.output)
        self.assertTrue((self.home / 'Library/LaunchAgents/com.opensurge.control.plist').exists())
        self.log.write_text('')
        calls = self.run_script('preinstall', expected=1, FIXTURE_DISABLED='control')
        self.assertIn(['repair-ui', 'preinstall', '1', 'disabled', 'control'], calls)
        self.log.write_text('')
        calls = self.run_script('postinstall')
        self.assertFalse(any(c[0] == 'repair-ui' for c in calls))

    def test_issue_134_both_disabled_without_installed_files(self):
        self.write(self.scripts / 'repair.tar.gz', 'fake')
        self.write(self.user / 'recovery.json', 'preserve recovery')
        for service in ('helper', 'control'):
            (self.fs / f'{service}.disabled').touch()
        helper = self.fs / 'Library/PrivilegedHelperTools/com.opensurge.helper'
        helper.unlink()
        payload = self.root / 'payload'
        self.system.rename(payload)
        calls = self.run_script('preinstall', expected=1)
        self.assertIn(['repair-ui', 'preinstall', '1', 'disabled', 'helper'], calls)
        self.assertFalse(any(c[0] == 'launchctl' and c[1] not in ('print', 'print-disabled') for c in calls))
        self.run_script('services.sh', 'check', HOME=str(self.home))
        self.assertIn('helper=disabled', self.output)
        self.assertIn('control=disabled', self.output)
        self.assertNotIn('files=present', self.output)

        # Approve both in the Swift decision loop. The injected executor can
        # only mutate the fixture. No installed repair script is available.
        self.log.write_text('')
        subprocess.run([REPO / 'tests/packaging/check-repair.sh', '--fixture', self.root],
                       env=dict(self.env, HOME=str(self.home)), check=True, timeout=90)
        calls = [json.loads(line) for line in self.log.read_text().splitlines()]
        self.assertEqual([c for c in calls if c[1] not in ('print', 'print-disabled')], [
            ['launchctl', 'enable', 'system/com.opensurge.helper'],
            ['launchctl', 'enable', 'gui/501/com.opensurge.control']])
        self.assertFalse(self.system.exists())
        self.assertFalse(helper.exists())
        self.run_script('preinstall')
        payload.rename(self.system)
        self.write(helper, 'fixture helper', executable=True)
        self.run_script('postinstall')
        self.assertIn('system/com.opensurge.helper ready', self.output)
        self.assertIn('gui/501/com.opensurge.control ready', self.output)
        self.assertEqual((self.user / 'recovery.json').read_text(), 'preserve recovery')
        self.assertEqual((self.user / 'credentials').read_text(), 'fixture-only credentials')

    def test_repair_override_requires_a_recognizable_answer_and_matching_job(self):
        for options, expected in [
            ({'FIXTURE_OVERRIDE_DENIED': 'helper'}, 'unknown'),
            ({'FIXTURE_OVERRIDE_EMPTY': 'helper'}, 'unknown'),
            ({'FIXTURE_OVERRIDE_VALUE': 'invalid'}, 'unknown'),
            ({'FIXTURE_OVERRIDE_VALUE': 'true'}, 'disabled'),
            ({'FIXTURE_OVERRIDE_VALUE': 'false'}, 'missing'),
            ({'FIXTURE_OVERRIDE_DEFAULT': 'helper'}, 'missing'),
            ({'FIXTURE_DISABLED': 'helper', 'FIXTURE_UNREADABLE': 'helper'}, 'unknown'),
        ]:
            with self.subTest(options=options):
                self.run_script('services.sh', 'check', HOME=str(self.home), **options)
                self.assertIn(f'helper={expected}', self.output)
        (self.fs / 'helper').touch()
        calls = self.run_script('services.sh', 'check', HOME=str(self.home),
                                FIXTURE_DISABLED='helper', FIXTURE_CONFLICT='helper')
        self.assertIn('helper=conflict', self.output)
        self.assertTrue(all(c[1] in ('print', 'print-disabled') for c in calls if c[0] == 'launchctl'))

    def test_offline_window_detects_occupied_port_and_refuses_to_replace_owner(self):
        (self.fs / 'helper').touch()
        self.run_script('services.sh', 'check', HOME=str(self.home), FIXTURE_OCCUPIED='yes')
        self.assertIn('control=occupied', self.output)
        self.assertIn('helper=ready', self.output)
        calls = self.run_script('services.sh', 'control', expected=1, HOME=str(self.home), FIXTURE_OCCUPIED='yes')
        self.assertTrue(all(c[1] in ('print', 'print-disabled') for c in calls if c[0] == 'launchctl'))

    def test_user_repair_restores_missing_agent_without_touching_gateway(self):
        calls = self.run_script('services.sh', 'control', HOME=str(self.home))
        agent = self.home / 'Library/LaunchAgents/com.opensurge.control.plist'
        self.assertIn(['launchctl', 'bootstrap', 'gui/501', str(agent)], calls)
        self.assertEqual(plistlib.loads(agent.read_bytes())['ProgramArguments'][0], str(self.user / 'bin/opensurge-control'))
        self.assertEqual((self.user / 'credentials').read_text(), 'fixture-only credentials')
        self.assertFalse(any(c[0] in ('omg', 'omg-recovery', 'pmset', 'kill') for c in calls))
        self.assertFalse(any(c[:2] == ['launchctl', 'bootout'] for c in calls))

    def test_user_repair_kickstarts_only_a_stopped_registered_service(self):
        (self.fs / 'control').touch()
        calls = self.run_script('services.sh', 'control', HOME=str(self.home), FIXTURE_CRASH='control')
        self.assertIn(['launchctl', 'kickstart', 'gui/501/com.opensurge.control'], calls)
        self.assertFalse(any(c[:2] in (['launchctl', 'bootout'], ['launchctl', 'bootstrap']) for c in calls))

    def helper_fixture(self):
        # Run only the relocated copy with an emulated privilege check. Keep
        # owner/mode validation, launchctl shims and the real script's logic.
        script = (self.scripts / 'repair-helper.sh').read_text()
        script = script.replace('"$EUID" == 0', '1 == 1')
        self.write(self.scripts / 'authorized-fixture', script, executable=True)
        shutil.copy2(self.scripts / 'installer-services.sh', self.system / 'share/installer-services.sh')

    def test_authorized_helper_repair_restores_only_helper(self):
        self.helper_fixture()
        calls = self.run_script('authorized-fixture')
        self.assertIn(['launchctl', 'bootstrap', 'system', str(self.fs / 'Library/LaunchDaemons/com.opensurge.helper.plist')], calls)
        self.assertEqual((self.system / 'config.yaml').read_text(), 'fixture: existing\n')
        self.assertEqual((self.user / 'bin/opensurge-control').read_text(), 'old control')
        self.log.write_text('')
        calls = self.run_script('authorized-fixture')
        self.assertFalse(any(c[0] in ('kill', 'pmset', 'omg', 'omg-recovery') for c in calls))
        self.assertTrue(all(c[1] in ('print', 'print-disabled') for c in calls if c[0] == 'launchctl'))

    def test_authorized_repair_refuses_disabled_or_writable_components(self):
        self.helper_fixture()
        calls = self.run_script('authorized-fixture', expected=1, FIXTURE_DISABLED='helper')
        self.assertFalse(any(c[0] == 'install' or c[:2] == ['launchctl', 'enable'] for c in calls))
        self.log.write_text('')
        (self.system / 'share/installer-services.sh').chmod(0o777)
        calls = self.run_script('authorized-fixture', expected=1)
        self.assertFalse(any(c[0] in ('launchctl', 'install') for c in calls))

    def test_repair_helper_rejects_unprivileged_execution(self):
        calls = self.run_script('repair-helper.sh', expected=1)
        self.assertEqual(calls, [])

    def test_postinstall_preserves_data_and_installs_exact_user_agent(self):
        self.run_script('postinstall')
        self.assertEqual((self.system / 'config.yaml').read_text(), 'fixture: existing\n')
        self.assertEqual((self.system / 'data/policies.json').read_text(), 'existing policies')
        self.assertEqual((self.user / 'credentials').read_text(), 'fixture-only credentials')
        agent = plistlib.loads((self.home / 'Library/LaunchAgents/com.opensurge.control.plist').read_bytes())
        self.assertEqual(agent['ProgramArguments'][:3],
                         [str(self.user / 'bin/opensurge-control'), '--config', str(self.system / 'config.yaml')])
        self.assertTrue((self.fs / 'Applications/OpenSurge.app').is_dir())
        self.assertFalse((self.fs / 'Applications/OpenSurge Menu Bar.app').exists())

    def test_first_install_initializes_config(self):
        (self.system / 'config.yaml').unlink()
        self.run_script('postinstall')
        self.assertEqual((self.system / 'config.yaml').read_text(), 'fixture: first-install\n')

    def test_running_gateway_blocks_uninstall(self):
        calls = self.run_script('uninstall-gui.sh', '--remove-all', expected=2, FIXTURE_GATEWAY='running')
        self.assertFalse(any(c[0] in ('launchctl', 'pmset', 'pkgutil') for c in calls))
        self.assertTrue((self.fs / 'Applications/OpenSurge.app').is_dir())
        self.assertTrue((self.system / 'config.yaml').exists())

    def test_keep_data_removes_programs_and_retains_reinstall_data(self):
        self.write(self.user / 'recovery.json', '{"stage":"prepared"}')
        calls = self.run_script('uninstall-gui.sh', '--keep-data')
        for path in (self.system / 'config.yaml', self.system / 'data/policies.json',
                     self.system / 'runtime/history', self.user / 'credentials', self.user / 'recovery.json',
                     self.fs / 'Library/Logs/OpenSurge/history.log'):
            self.assertTrue(path.exists(), str(path))
        for path in (self.system / 'bin', self.system / 'share', self.user / 'bin',
                     self.user / 'control-endpoint.json', self.fs / 'Applications/OpenSurge.app',
                     self.fs / 'Applications/OpenSurge Menu Bar.app',
                     self.fs / 'Library/PrivilegedHelperTools/com.opensurge.helper'):
            self.assertFalse(path.exists(), str(path))
        self.assertIn(['pkgutil', '--forget', 'com.opensurge.installer'], calls)
        self.assertFalse(any(c[0] == 'kill' for c in calls))

    def test_remove_all_removes_both_data_roots_and_logs(self):
        self.run_script('uninstall-gui.sh', '--remove-all')
        for path in (self.system, self.user, self.fs / 'Library/Logs/OpenSurge', self.fs / 'var/run/opensurge'):
            self.assertFalse(path.exists(), str(path))

    def test_builder_refuses_to_overwrite_an_existing_package(self):
        package = self.root / 'previous.pkg'
        package.write_bytes(b'previous artifact')
        result = subprocess.run(['/bin/bash', str(REPO / 'scripts/build-gui-installer.sh')],
                                env=dict(self.env, OPENSURGE_PKG_OUTPUT=str(package)),
                                text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=5)
        self.assertEqual(result.returncode, 1, result.stdout)
        self.assertIn('package already exists', result.stdout)
        self.assertEqual(package.read_bytes(), b'previous artifact')

    def test_builder_rejects_prebuilt_core_before_building(self):
        package = self.root / 'fresh.pkg'
        stale = self.root / 'mihomo'
        marker = self.root / 'stale-core-executed'
        self.write(stale, f'#!/bin/sh\ntouch "{marker}"\n', executable=True)
        result = subprocess.run(['/bin/bash', str(REPO / 'scripts/build-gui-installer.sh')],
                                env=dict(self.env, OPENSURGE_PKG_OUTPUT=str(package),
                                         OPENSURGE_MIHOMO_BINARY=str(stale)),
                                text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=5)
        self.assertEqual(result.returncode, 1, result.stdout)
        self.assertIn('prebuilt mihomo is not accepted', result.stdout)
        self.assertFalse(marker.exists())
        self.assertFalse(package.exists())


if __name__ == '__main__':
    unittest.main(verbosity=2)
