"""Controlled main-TUN probe. The same code runs in the Lima guest via python3 -c."""
from concurrent.futures import ThreadPoolExecutor, wait
from contextlib import contextmanager
from pathlib import Path
import hashlib
import http.client
import http.server
import ipaddress
import json
import os
import socket
import socketserver
import statistics
import subprocess
import sys
import threading
import time

BULK = bytes(range(256)) * 16384  # 4 MiB per transfer


def lookup(gateway, host, transport):
    output = subprocess.check_output([
        'dig', '-4', '+time=3', '+tries=1', '+short', '+ignore', '+' + transport,
        '@' + gateway, host, 'A'], text=True, timeout=6)
    address = ipaddress.ip_address(output.strip())
    if address not in ipaddress.ip_network('198.18.0.0/16'):
        raise ValueError('gateway did not return a fake IPv4 address')
    return str(address)


def guest(gateway, source, host, port, mode, topology):
    port = int(port)  # The guest receives strings from limactl via sys.argv.
    measure = topology == 'same_lan'
    fake = lookup(gateway, host, 'notcp')
    if lookup(gateway, host, 'tcp') != fake:
        raise ValueError('TCP and UDP DNS mappings differ')
    route = subprocess.check_output(['ip', '-4', 'route', 'get', fake], text=True)
    route = ' '.join(route.split()) + ' '
    if not all(field in route for field in ('via ' + gateway + ' ', 'dev omg0 ', 'src ' + source + ' ')):
        raise ValueError('fake IPv4 route bypassed the lab gateway')

    def request(path, expected):
        start = time.monotonic()
        conn = http.client.HTTPConnection(fake, port, timeout=10, source_address=(source, 0))
        try:
            conn.connect()
            client_port = conn.sock.getsockname()[1]
            headers = {'Host': host, 'X-Lab-Port': str(client_port)}
            if path == '/upload':
                conn.request('POST', path, body=BULK, headers=headers)
            else:
                conn.request('GET', path, headers=headers)
            response = conn.getresponse()
            if response.status != 200 or response.read() != expected:
                raise ValueError('unexpected controlled HTTP response')
            return time.monotonic() - start
        finally:
            conn.close()

    # The origin verifies this exact live TCP flow before it sends the response.
    request('/identity', b'ok')
    udp_sizes = []
    udp_ms = []
    if mode == 'direct':
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
            sock.bind((source, 0))
            sock.settimeout(5)
            sock.connect((fake, port))
            # Linux IPv4 PMTU discovery otherwise may reject the large send locally.
            if sys.platform.startswith('linux'):
                sock.setsockopt(socket.IPPROTO_IP, 10, 0)  # IP_MTU_DISCOVER, IP_PMTUDISC_DONT
            for size in ([64, 3256] + [64] * 20 if measure else [64]):
                data = os.urandom(size)
                start = time.monotonic()
                sock.send(data)
                if sock.recv(64) != hashlib.sha256(data).digest():
                    raise ValueError('UDP payload digest mismatch')
                if len(udp_sizes) >= 2:
                    udp_ms.append(round((time.monotonic() - start) * 1000, 3))
                udp_sizes.append(size)
    result = dict(source=source, host=host, mode=mode, fake_a=fake, topology=topology,
                  dns=['udp', 'tcp'], udp_verified_bytes=udp_sizes)
    if udp_ms:
        result.update(udp_ms=udp_ms, udp_median_ms=statistics.median(udp_ms))
    if measure:
        def rate(seconds, connections=1):
            return round(len(BULK) * 8e-6 * connections / seconds, 2)

        small = [request('/short', b'ok') for _ in range(10)]
        result.update(http_ms=[round(t * 1000, 3) for t in small],
                      http_median_ms=round(statistics.median(small) * 1000, 3),
                      bulk_bytes=len(BULK),
                      download_mbps=[rate(request('/bulk', BULK)) for _ in range(3)],
                      upload_mbps=[rate(request('/upload', b'ok')) for _ in range(3)])
        with ThreadPoolExecutor(max_workers=4) as pool:
            start = time.monotonic()
            list(pool.map(lambda _: request('/bulk', BULK), range(4)))
            result['four_downloads_mbps'] = rate(time.monotonic() - start, 4)
    print(json.dumps(result))


def match_tun_flow(connections, source, client_port, host, port, mode):
    policy = 'DIRECT' if mode == 'direct' else 'lab-http-only'
    expected = dict(sourceIP=source, sourcePort=str(client_port), host=host,
                    destinationPort=str(port), inboundName='DEFAULT-TUN',
                    network='tcp', dnsMode='fake-ip')
    for connection in connections:
        meta = connection.get('metadata', {})
        if (str(meta.get('type')).lower() == 'tun' and policy in connection.get('chains', [])
                and all(str(meta.get(k)) == value for k, value in expected.items())):
            return dict(expected, policy=policy)
    raise ValueError('expected live IPv4 TCP flow missing from DEFAULT-TUN')


def live_connections():
    # Only the fixed, loopback-only Lab controller. Never write its response
    # or unrelated connection metadata to disk.
    controller = http.client.HTTPConnection('127.0.0.1', 19090, timeout=3)
    try:
        controller.request('GET', '/connections')
        response = controller.getresponse()
        if response.status != 200:
            raise ValueError('Lab controller did not return live connections')
        return json.load(response).get('connections') or []
    finally:
        controller.close()


class Origin(http.server.BaseHTTPRequestHandler):
    timeout = 10

    def do_POST(self):
        if (self.path != '/upload' or self.headers.get('Content-Length') != str(len(BULK))
                or self.rfile.read(len(BULK)) != BULK):
            self.send_error(400)
            return
        self.respond(b'ok')

    def do_GET(self):
        if self.path == '/identity':
            self.server.flow = match_tun_flow(
                live_connections(), self.server.source, int(self.headers['X-Lab-Port']),
                self.server.host, self.server.port, self.server.mode)
        self.respond(BULK if self.path == '/bulk' else b'ok')

    def respond(self, data):
        self.send_response(200)
        self.send_header('Content-Length', str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, *args):
        pass


class Digest(socketserver.BaseRequestHandler):
    def handle(self):
        data, sock = self.request
        sock.sendto(hashlib.sha256(data).digest(), self.client_address)


@contextmanager
def serve(server):
    with server:
        worker = threading.Thread(target=server.serve_forever, args=(0.1,), daemon=True)
        worker.start()
        try:
            yield server
        finally:
            server.shutdown()
            worker.join()


def sample_core(pid):
    # macOS ps time is cumulative user + system CPU. RSS is in KiB.
    cpu, rss = subprocess.check_output(
        ['/bin/ps', '-p', str(pid), '-o', 'time=', '-o', 'rss='], text=True, timeout=3).split()
    seconds = 0
    for field in cpu.split(':'):
        seconds = 60 * seconds + float(field)
    return seconds, int(rss)


def measure_core(pid, command):
    start_cpu, rss = sample_core(pid)
    start = time.monotonic()
    with ThreadPoolExecutor(max_workers=1) as pool:
        job = pool.submit(subprocess.check_output, command, timeout=90)
        while not wait([job], timeout=0.2).done:
            rss = max(rss, sample_core(pid)[1])
        result = json.loads(job.result())
    cpu, end_rss = sample_core(pid)
    duration = time.monotonic() - start
    result.update(core_pid=pid, core_sampled_max_rss_kib=max(rss, end_rss),
                  elapsed_s=round(duration, 3), core_cpu_s=round(cpu - start_cpu, 3),
                  core_avg_cpu_pct=round(100 * (cpu - start_cpu) / duration, 2))
    return result


def probe(client, gateway, source, host, port, mode, origin_port, topology, state):
    bind = ('127.0.0.1', int(origin_port))
    with serve(http.server.ThreadingHTTPServer(bind, Origin)) as origin, serve(socketserver.UDPServer(bind, Digest)):
        origin.source, origin.host, origin.port, origin.mode = source, host, port, mode
        origin.flow = None
        command = ['limactl', 'shell', client, '--', 'python3', '-c', Path(__file__).read_text(),
                   'guest', gateway, source, host, port, mode, topology]
        if topology == 'same_lan':
            result = measure_core(json.loads(Path(state).read_text())['pid_mihomo'], command)
        else:
            result = json.loads(subprocess.check_output(command, timeout=90))
        if not origin.flow:
            raise ValueError('origin did not verify a live TUN flow')
        print(json.dumps(dict(result, flow=origin.flow), indent=2))


if __name__ == '__main__':
    if sys.argv[1] == 'guest':
        guest(*sys.argv[2:])
    else:
        probe(*sys.argv[1:])
