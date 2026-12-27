#!/usr/bin/env python3
"""Exercise the embedded React app, Wails WKWebView and real loopback Control API.

Run after make web-build in a logged-in macOS session. Only the test build
answers WebKit's file panel with generated files. Drop events use disk-backed
Files obtained through the same panel. No Finder or Accessibility automation.
"""
import hashlib
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import tempfile
import time
from contextlib import contextmanager

ROOT = Path(__file__).resolve().parents[2]
DESKTOP = ROOT / 'apps/desktop'
SIZES = (19986, 8 << 20, 10 << 20)


@contextmanager
def process(command, **kwargs):
    child = subprocess.Popen(command, **kwargs)
    try:
        yield child
    finally:
        child.terminate()
        try:
            child.wait(timeout=8)
        except subprocess.TimeoutExpired:
            child.kill()
            child.wait()


def build_host(tmp):
    host = tmp / 'desktop'
    shutil.copytree(DESKTOP, host)
    subprocess.run(['go', 'mod', 'edit', f'-replace=open-mihomo-gateway={ROOT}'], cwd=host, check=True)
    native = host / 'internal/native/window_darwin.m'
    main = host / 'main.go'
    # Never compile the test panel handler into a shipping application.
    driver = Path(__file__).with_name('source_import.m').read_text()
    native.write_text(native.read_text().replace(
        '@implementation OpenSurgeWebViewGuard\n', '@implementation OpenSurgeWebViewGuard\n' + driver,
    ).replace('if (rememberFrame) {', 'if (rememberFrame) { [guard startImportTest];', 1))
    main.write_text(main.read_text().replace('URL: "/dashboard"', 'URL: "/sources"'))
    subprocess.run(['go', 'build', '-tags', 'production,private_mac_apis',
                    '-ldflags', '-extldflags=-mmacosx-version-min=13.0', '-o', tmp / 'ImportTest', '.'], cwd=host, check=True,
                   env=dict(os.environ, MACOSX_DEPLOYMENT_TARGET='13.0', CGO_CFLAGS='-mmacosx-version-min=13.0',
                            CGO_LDFLAGS='-mmacosx-version-min=13.0'))


def wait_for(child, path, timeout):
    deadline = time.monotonic() + timeout
    while not path.exists():
        if child.poll() is not None:
            raise RuntimeError(f'{child.args[0]} exited with {child.returncode}')
        if time.monotonic() >= deadline:
            raise TimeoutError(f'waiting for {path.name}')
        time.sleep(.1)


def run(tmp):
    build_host(tmp)
    subprocess.run(['go', 'build', '-o', tmp / 'Control', './cmd/opensurge-control'], cwd=ROOT, check=True)
    with socket.socket() as listener:
        listener.bind(('127.0.0.1', 0))
        port = listener.getsockname()[1]
    store = tmp / 'store'
    config = tmp / 'config.yaml'
    config.write_text(f"""gateway:
  mode: same_wifi_dhcp
  interface: en0
  lan_ip: 192.168.1.20
  upstream_interface: en0
dhcp:
  enabled: true
  range_start: 192.168.1.120
  range_end: 192.168.1.199
transparent:
  mode: tun
mihomo:
  api_addr: http://127.0.0.1:1
runtime:
  dir: {tmp}/runtime
""")
    inputs = {}
    prefix = "\ufeffrules: ['MATCH,DIRECT']\r\n# 香港 ".encode()
    for size in SIZES:
        for mode in ('pick', 'drop'):
            name = f'{mode}-本地 {size}.yaml'
            data = prefix + b'x' * (size - len(prefix) - 2) + b'\r\n'
            (tmp / name).write_bytes(data)
            inputs[name] = data
    (tmp / 'files.json').write_text(json.dumps(list(inputs)))
    # Disconnected helper socket and fresh runtime/store prevent real mutations.
    with process([tmp / 'Control', '--config', config, '--store', store, '--helper-socket', tmp / 'none.sock',
                  '--addr', f'127.0.0.1:{port}'], stdout=subprocess.DEVNULL) as control:
        wait_for(control, store / 'control-endpoint.json', 10)
        with process([tmp / 'ImportTest', '--control-dir', store], cwd=tmp,
                     env=dict(os.environ, OPENSURGE_IMPORT_TEST=str(tmp))) as host:
            wait_for(host, tmp / 'complete', 90)
            sources = json.loads((store / 'sources.json').read_text())
            assert len(sources) == len(inputs)
            for source in sources:
                name = source['name']
                data = inputs.pop(name)
                assert source['kind'] == 'mihomo_profile' and source['valid'] and not source['applied']
                assert source['size'] == len(data) and source['digest'] == hashlib.sha256(data).hexdigest()
                assert Path(source['snapshot_path']).read_bytes() == data
                print(f'PASS {name} · {len(data)} bytes · exact match', flush=True)
            assert not inputs


if __name__ == '__main__':
    with tempfile.TemporaryDirectory(prefix='opensurge-import-') as directory:
        run(Path(directory).resolve())
