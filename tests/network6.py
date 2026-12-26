"""Run the real service between a client, a node and a small internet, over IPv6.

This needs root, IPv6, nft, ip6tables, BusyBox, OpenSSL, the control program and
Xray. It writes to /usr/lib/q-lite, /etc/q-lite and /var/run/q-lite, so use a machine
that you can throw away, never a router:

    CGO_ENABLED=0 go build -o /tmp/control ./cmd/q-lite
    python3 tests/network6.py /tmp/control /path/to/xray
"""
import errno
import json
import os
from pathlib import Path
import re
import shutil
import signal
import socket
import struct
import subprocess
import sys
import tempfile
import threading
import time

ROOT = Path(__file__).resolve().parents[1]
LIB, HOME, RUN = Path('/usr/lib/q-lite'), Path('/etc/q-lite'), Path('/var/run/q-lite')
OWN = 'fd51:4c69:7465::1'
# While these exist, ip6tables claims to be busy: always, or for its first new chain.
BUSY, BUSY_ONCE = Path('/run/q-lite-test-busy'), Path('/run/q-lite-test-once')
# Mainland and foreign, by the bundled rules. All of them live in the internet here.
CN4, CN6, CN_DNS = '114.114.114.80', '240e::80', '223.5.5.5'
WORLD4, WORLD6, WORLD_DNS, WORLD_DNS6 = '93.184.216.34', '2606:2800:220:1::80', '1.1.1.1', '2606:4700:4700::1111'
NODE4, NODE6, ROUTER_WAN6 = '198.51.100.7', '2001:db8:7::7', '2001:db8:2::2'
V4_ONLY_NODE = '192.0.2.7'
CLIENT4, CLIENT6, LAN4, LAN6 = '192.168.8.10', '2001:db8:1::10', '192.168.8.1', '2001:db8:1::1'
GUEST4, GUEST6, GATE4, GATE6 = '192.168.9.10', '2001:db8:9::10', '192.168.9.1', '2001:db8:9::1'
CN_NAME, WORLD_NAME = 'www.baidu.com', 'www.google.com'
V6_ONLY_NAME = 'ipv6-only.example.org'


def sh(command, check=True):
    done = subprocess.run(command, shell=True, capture_output=True, text=True)
    if check and done.returncode:
        raise RuntimeError(f'{command}\n{done.stdout}{done.stderr}')
    return done.stdout


def ns(name, command, check=True):
    return sh(f'ip netns exec {name} sh -c {json.dumps(command)}', check)


# --- Servers. Each reply names the address that the request came from. ---

def serve(address, port, kind):
    family = socket.AF_INET6 if ':' in address else socket.AF_INET
    s = socket.socket(family, kind)
    s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    if family == socket.AF_INET6:
        s.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 1)
    s.bind((address, port))
    if kind == socket.SOCK_STREAM:
        s.listen(64)
    return s


def answer(query, tag):
    """A records and AAAA records that show which resolver was asked."""
    name, pos = [], 12
    while query[pos]:
        name.append(query[pos + 1:pos + 1 + query[pos]])
        pos += 1 + query[pos]
    question = query[12:pos + 5]
    kind = struct.unpack('!H', query[pos + 1:pos + 3])[0]
    data = {1: socket.inet_pton(socket.AF_INET, tag[0]), 28: socket.inet_pton(socket.AF_INET6, tag[1])}.get(kind)
    if kind == 1 and b'.'.join(name) == V6_ONLY_NAME.encode():
        data = None
    head = query[:2] + b'\x81\x80\x00\x01' + (b'\x00\x01' if data else b'\x00\x00') + b'\0' * 4
    return head + question + (b'\xc0\x0c' + struct.pack('!HHIH', kind, 1, 60, len(data)) + data if data else b'')


def loop(work):
    def run():
        while True:
            try:
                work()
            except OSError:
                time.sleep(0.01)
    threading.Thread(target=run, daemon=True).start()


def echo(address, port):
    tcp, udp = serve(address, port, socket.SOCK_STREAM), serve(address, port, socket.SOCK_DGRAM)

    def one(conn, peer):
        with conn:
            conn.settimeout(5)
            if conn.recv(100):
                conn.sendall(peer[0].encode())

    def accept():
        conn, peer = tcp.accept()
        threading.Thread(target=lambda: one(conn, peer), daemon=True).start()

    def datagram():
        _, peer = udp.recvfrom(2000)
        udp.sendto(peer[0].encode(), peer)
    loop(accept)
    loop(datagram)


def resolver(address, tag):
    tcp, udp = serve(address, 53, socket.SOCK_STREAM), serve(address, 53, socket.SOCK_DGRAM)

    def one(conn):
        with conn:
            conn.settimeout(5)
            while head := conn.recv(2):
                reply = answer(conn.recv(struct.unpack('!H', head)[0]), tag)
                conn.sendall(struct.pack('!H', len(reply)) + reply)

    def accept():
        conn, _ = tcp.accept()
        threading.Thread(target=lambda: one(conn), daemon=True).start()

    def datagram():
        query, peer = udp.recvfrom(2000)
        udp.sendto(answer(query, tag), peer)
    loop(accept)
    loop(datagram)


def servers(where):
    if where == 'internet':
        for address in (CN4, CN6, WORLD4, WORLD6):
            for port in (80, 443, 5000):
                echo(address, port)
        resolver(CN_DNS, (CN4, CN6))
        resolver(WORLD_DNS, (WORLD4, WORLD6))
        resolver(WORLD_DNS6, (WORLD4, WORLD6))
        resolver('2001:4860:4860::8888', ('192.0.2.66', '2001:db8:bad::1'))
    elif where == 'router':
        # Stands in for dnsmasq, which would give away what a client looks up.
        for address in ('127.0.0.1', LAN4, LAN6):
            resolver(address, ('192.0.2.53', '2001:db8:53::53'))
    else:
        echo('::', 5000)
    print('ready', flush=True)
    signal.pause()


# --- The client. It runs in its own network and prints what happened. ---

def fetch(kind, host, port, timeout=6):
    info = socket.getaddrinfo(host, port, type=kind)[0]
    start = time.monotonic()
    with socket.socket(info[0], kind) as s:
        s.settimeout(timeout)
        try:
            s.connect(info[4])
            s.send(b'hello')
            got = s.recv(200).decode()
        except OSError as e:
            got = 'silent' if isinstance(e, TimeoutError) else 'refused' if e.errno in (errno.ECONNREFUSED, errno.EACCES, errno.EHOSTUNREACH, errno.ENETUNREACH) else repr(e)
    if got == 'refused' and time.monotonic() - start > 2:
        got = 'refused late'
    return got


def lookup(server, name, kind, tcp=False):
    q = b'\x12\x34\x01\x00\x00\x01' + b'\0' * 6 + b''.join(bytes([len(p)]) + p.encode() for p in name.split('.')) + b'\0' + struct.pack('!HH', kind, 1)
    info = socket.getaddrinfo(server, 53, type=socket.SOCK_STREAM if tcp else socket.SOCK_DGRAM)[0]
    with socket.socket(info[0], info[1]) as s:
        s.settimeout(6)
        try:
            s.connect(info[4])
            s.send((struct.pack('!H', len(q)) if tcp else b'') + q)
            b = s.recv(1500)
            if tcp:
                b = b[2:] or s.recv(1500)
        except OSError as e:
            return 'refused' if e.errno == errno.ECONNREFUSED else 'silent' if isinstance(e, TimeoutError) else repr(e)
    if b[3] & 15:
        return f'rcode {b[3] & 15}'
    if not struct.unpack('!H', b[6:8])[0]:
        return 'none'
    return socket.inet_ntop(socket.AF_INET if kind == 1 else socket.AF_INET6, b[-4 if kind == 1 else -16:])


def client(jobs):
    out = {}

    def one(name, job):
        out[name] = {'tcp': lambda *a: fetch(socket.SOCK_STREAM, *a), 'udp': lambda *a: fetch(socket.SOCK_DGRAM, *a), 'dns': lookup}[job[0]](*job[1:])
    threads = [threading.Thread(target=one, args=item) for item in jobs.items()]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    print(json.dumps(out))


def ask(where='client', **jobs):
    done = subprocess.run(['ip', 'netns', 'exec', where, sys.executable, __file__, 'client', json.dumps(jobs)], capture_output=True, text=True, timeout=120)
    assert done.returncode == 0, done.stderr
    return json.loads(done.stdout)


def expect(title, got, want):
    bad = {k: (got.get(k), v) for k, v in want.items() if got.get(k) != v}
    if bad:
        print(ns('router', 'cat /var/run/q-lite/ipv6; nft -t list table ip6 q_lite | head -60; ip6tables-save; ip -6 rule; cat /var/run/q-lite/service-events', False))
        sys.exit(f'FAILED {title}: ' + '; '.join(f'{k}: got {a!r}, not {b!r}' for k, (a, b) in bad.items()))
    print('ok  ', title, flush=True)


# --- The network ---

def build():
    for name in ('client', 'guest', 'router', 'internet', 'node', 'node4'):
        sh(f'ip netns add {name}')
        ns(name, 'ip link set lo up; sysctl -qw net.ipv6.conf.all.accept_dad=0 net.ipv6.conf.default.accept_dad=0')
    for a, b in (('client', 'router'), ('guest', 'router'), ('router', 'internet'), ('node', 'internet'), ('node4', 'internet')):
        sh(f'ip link add {a}-{b} netns {a} type veth peer name {b}-{a} netns {b}')
        ns(a, f'ip link set {a}-{b} up')
        ns(b, f'ip link set {b}-{a} up')
    # TCP offload over veth needs checksums that TPROXY and Xray would not see.
    ns('router', 'ip link add br-lan type bridge; ip link set router-client master br-lan; ip link set br-lan up; sysctl -qw net.ipv4.ip_forward=1 net.ipv6.conf.all.forwarding=1')
    ns('internet', 'sysctl -qw net.ipv4.ip_forward=1 net.ipv6.conf.all.forwarding=1')
    # A second, independent node never has a public IPv6 address or route.
    ns('internet', 'ip addr add 192.0.2.1/24 dev internet-node4')
    ns('node4', f'ip addr add {V4_ONLY_NODE}/24 dev node4-internet; ip route add default via 192.0.2.1')
    for where, dev, four, six in (
            ('client', 'client-router', CLIENT4 + '/24', CLIENT6 + '/64'), ('router', 'br-lan', LAN4 + '/24', LAN6 + '/64'),
            ('guest', 'guest-router', GUEST4 + '/24', GUEST6 + '/64'), ('router', 'router-guest', GATE4 + '/24', GATE6 + '/64'),
            ('router', 'router-internet', '203.0.113.2/24', ROUTER_WAN6 + '/64'), ('internet', 'internet-router', '203.0.113.1/24', '2001:db8:2::1/64'),
            ('node', 'node-internet', NODE4 + '/24', NODE6 + '/64'), ('internet', 'internet-node', '198.51.100.1/24', '2001:db8:7::1/64')):
        ns(where, f'ip addr add {four} dev {dev}; ip -6 addr add {six} dev {dev} nodad')
    for where, four, six in (('client', LAN4, LAN6), ('guest', GATE4, GATE6), ('router', '203.0.113.1', '2001:db8:2::1'), ('node', '198.51.100.1', '2001:db8:7::1')):
        ns(where, f'ip route add default via {four}; ip -6 route add default via {six}')
    # Linux leaves out some ICMP errors when many are due at once. We look for each.
    ns('router', 'sysctl -qw net.ipv6.icmp.ratelimit=0')
    # Where bridge filtering is loaded already, a new network starts with it on.
    ns('router', 'cd /proc/sys/net/bridge && echo 0 >bridge-nf-call-ip6tables && echo 0 >bridge-nf-call-iptables', False)
    # The router does not translate, so a server sees who really asked.
    ns('internet', 'ip route add 192.168.8.0/24 via 203.0.113.2; ip -6 route add 2001:db8:1::/64 via 2001:db8:2::2')
    ns('internet', 'ip route add 192.168.9.0/24 via 203.0.113.2; ip -6 route add 2001:db8:9::/64 via 2001:db8:2::2')
    for address in (CN4, CN_DNS, WORLD4, WORLD_DNS):
        ns('internet', f'ip addr add {address}/32 dev lo')
    for address in (CN6, WORLD6, WORLD_DNS6, '2001:4860:4860::8888'):
        ns('internet', f'ip -6 addr add {address}/128 dev lo')


def background(where, *command):
    p = subprocess.Popen(['ip', 'netns', 'exec', where, *command], stdout=subprocess.PIPE, text=True)
    return p


def start_servers():
    for where in ('internet', 'router', 'client'):
        p = background(where, sys.executable, __file__, 'serve', where)
        assert p.stdout.readline() == 'ready\n', where


def start_node(xray, tmp, where='node', address=NODE4):
    tmp = Path(tmp, where)
    tmp.mkdir()
    out = subprocess.run([xray, 'x25519'], capture_output=True, text=True, check=True).stdout.splitlines()
    private, public = (line.split(':')[1].strip() for line in out[:2])
    # REALITY borrows the handshake of a real site.
    sh(f'openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 2 -subj /CN=site.test -keyout {tmp}/key -out {tmp}/cert')
    background(where, 'openssl', 's_server', '-accept', '127.0.0.1:8443', '-key', f'{tmp}/key', '-cert', f'{tmp}/cert', '-tls1_3', '-quiet', '-alpn', 'h2,http/1.1')
    user = '00000000-0000-4000-8000-000000000002'
    Path(tmp, 'node.json').write_text(json.dumps({
        'log': {'loglevel': 'warning'},
        'inbounds': [{'port': 443, 'listen': address, 'protocol': 'vless', 'settings': {'clients': [{'id': user, 'flow': 'xtls-rprx-vision'}], 'decryption': 'none'},
                      'streamSettings': {'network': 'tcp', 'security': 'reality', 'realitySettings': {'target': '127.0.0.1:8443', 'serverNames': ['site.test'], 'privateKey': private, 'shortIds': ['aabb']}}}],
        'outbounds': [{'protocol': 'freedom'}]}))
    background(where, xray, 'run', '-config', f'{tmp}/node.json')
    return {'Host': address, 'Port': 443, 'Name': where, 'UUID': user, 'Key': public, 'SNI': 'site.test', 'ShortID': 'aabb', 'Fingerprint': 'chrome'}


def install(control, xray, tmp):
    for path in (LIB, HOME, RUN):
        path.mkdir(parents=True, exist_ok=True)
    for name in ('run', 'firewall', 'firewall6', 'policy'):
        shutil.copy(ROOT / 'root/usr/lib/q-lite' / name, LIB)
        # Routers use BusyBox, but not always its own ip command, which knows fewer tables.
        text = (LIB / name).read_text()
        (LIB / name).write_text(text.replace('#!/bin/sh\n', f'#!/bin/busybox ash\nip() {{ {shutil.which("ip")} "$@"; }}\n', 1))
    shutil.copy(control, LIB / 'control')
    shutil.copy(xray, LIB / 'xray')
    shutil.copy(ROOT / 'rules/geoip.dat', LIB)
    shutil.copy(ROOT / 'rules/geosite.dat', LIB)
    (LIB / 'full').touch()
    Path('/etc/init.d').mkdir(exist_ok=True)
    Path('/etc/init.d/q-lite').write_text('#!/bin/sh\nexit 0\n')
    Path('/etc/init.d/q-lite').chmod(0o755)
    stubs = Path(tmp, 'bin')
    stubs.mkdir()
    (stubs / 'ubus').write_text('#!/bin/sh\necho "$2"\n')
    (stubs / 'jsonfilter').write_text(f'#!/bin/sh\ncase "$*" in *network.interface.guest*l3_device*) echo router-guest;; *network.interface.guest*) echo {GATE4};; *l3_device*) echo br-lan;; *) echo {LAN4};; esac\n')
    (stubs / 'ip6tables').write_text(f"""#!/bin/sh
[ ! -e {BUSY} ] || exit 4
case "$*" in *'-N Q_LITE_V6') [ ! -e {BUSY_ONCE} ] || {{ rm {BUSY_ONCE}; exit 4; }};; esac
exec {shutil.which('ip6tables')} "$@"
""")
    for f in stubs.iterdir():
        f.chmod(0o755)
    return stubs


class Service:
    def __init__(self, stubs, node):
        self.stubs, self.proc = stubs, None
        self.path = f'{stubs}:/usr/sbin:/usr/bin:/sbin:/bin'
        assert self.rpc(action='state')['options']['ipv6'] == 'auto', 'new installation'
        self.id = self.rpc(action='saveNode', node=node)['focus']

    def rpc(self, **request):
        body = json.dumps({'payload': json.dumps(request)})
        done = subprocess.run(['ip', 'netns', 'exec', 'router', LIB / 'control', 'action'], input=body, capture_output=True, text=True, env=dict(os.environ, PATH=self.path))
        reply = json.loads(done.stdout)
        assert 'error' not in reply, reply
        return reply

    def start(self, path=None, **options):
        state = self.rpc(action='state')
        self.rpc(action='apply', options={**state['options'], 'selected': self.id, 'mode': 'split', 'udp': True, 'quic': False, 'proxy': '', 'direct': '', 'fallback': 'proxy', 'ipv6': 'block', 'lans': '', 'clients': '', **options})
        self.proc = subprocess.Popen(['ip', 'netns', 'exec', 'router', LIB / 'run', 'manual'], env=dict(os.environ, PATH=path or self.path), start_new_session=True)
        for _ in range(600):
            time.sleep(0.1)
            if self.status() == 'running':
                return self.ipv6()
            assert self.proc.poll() is None, (RUN / 'service-events').read_text()
        raise AssertionError('no start: ' + self.status())

    def status(self):
        return (RUN / 'status').read_text().strip() if (RUN / 'status').exists() else ''

    def ipv6(self):
        return self.rpc(action='state')['ipv6']

    def stop(self):
        os.killpg(self.proc.pid, signal.SIGTERM)
        self.proc.wait(30)
        assert 'q_lite' not in ns('router', 'nft list ruleset') and 'Q_LITE' not in ns('router', 'ip6tables-save; iptables-save'), ns('router', 'nft list ruleset; ip6tables-save')
        assert OWN not in ns('router', 'ip -6 addr') and '109:' not in ns('router', 'ip -6 rule; ip rule')
        assert '19534' not in ns('router', 'ip -6 route show table all; ip -6 rule')
        left = {f.name for f in RUN.iterdir()} & {'lan6', 'table6', 'udp6', 'ipv6', 'cn6.nft'}
        assert not left, left


def link_local():
    return re.search(r'inet6 (fe80::\S+)/', ns('router', 'ip -6 addr show dev br-lan'))[1] + '%client-router'


DNS = {
    'router a': ('dns', LAN6, WORLD_NAME, 1), 'router aaaa': ('dns', LAN6, WORLD_NAME, 28), 'router tcp': ('dns', LAN6, WORLD_NAME, 1, True),
    'cn a': ('dns', LAN6, CN_NAME, 1), 'cn aaaa': ('dns', LAN6, CN_NAME, 28),
    'four aaaa': ('dns', LAN4, WORLD_NAME, 28), 'tcp aaaa': ('dns', LAN4, WORLD_NAME, 28, True),
    'other server': ('dns', '2001:4860:4860::8888', WORLD_NAME, 1), 'four': ('dns', LAN4, WORLD_NAME, 1), 'four cn aaaa': ('dns', LAN4, CN_NAME, 28),
}
WEB = {
    'cn tcp': ('tcp', CN6, 80), 'cn udp': ('udp', CN6, 5000), 'cn quic': ('udp', CN6, 443),
    'world tcp': ('tcp', WORLD6, 80), 'world udp': ('udp', WORLD6, 5000), 'world quic': ('udp', WORLD6, 443),
    'four tcp': ('tcp', WORLD4, 80), 'four cn': ('tcp', CN4, 80), 'four udp': ('udp', WORLD4, 5000),
}
FOUR = {'four tcp': NODE4, 'four cn': CLIENT4, 'four udp': NODE4}


def check_dual_path(title, where='client', server=LAN4):
    # Exercise addresses supplied by the resolver, not just the literal-IP routes.
    records = ask(where, a=('dns', server, WORLD_NAME, 1), aaaa=('dns', server, WORLD_NAME, 28),
                  only=('dns', server, V6_ONLY_NAME, 28, True))
    expect(title + ' DNS', records, {'a': WORLD4, 'aaaa': WORLD6, 'only': WORLD6})
    expect(title + ' connections', ask(where, tcp4=('tcp', records['a'], 80), tcp6=('tcp', records['aaaa'], 80),
                                       udp6=('udp', records['only'], 5000)),
           {'tcp4': NODE4, 'tcp6': NODE6, 'udp6': NODE6})


def wait_for_node(service, state, source):
    # A successful control RPC only requests a change. The active DNS resolver
    # and both traffic families must agree with the new node before this passes.
    want = {'a': WORLD4, 'aaaa': WORLD6 if state == 'proxy' else 'none',
            'cn': CN6, 'tcp4': source, 'tcp6': NODE6 if state == 'proxy' else 'refused'}
    deadline = time.monotonic() + 60
    got = {}
    while time.monotonic() < deadline:
        assert service.proc.poll() is None, (RUN / 'service-events').read_text()
        if service.status() == 'running' and not (RUN / 'again').exists() and service.ipv6() == state:
            got = ask(a=('dns', LAN4, WORLD_NAME, 1), aaaa=('dns', LAN4, WORLD_NAME, 28),
                      cn=('dns', LAN4, CN_NAME, 28), tcp4=('tcp', WORLD4, 80), tcp6=('tcp', WORLD6, 80))
            if got == want and service.status() == 'running' and not (RUN / 'again').exists():
                return
        time.sleep(0.25)
    raise AssertionError((service.status(), service.ipv6(), state, got, want))


def lite(service, none):
    """Lite with nft looks for lost rules less often than Full, but it does look."""
    (LIB / 'full').unlink()

    def rules():
        # The mainland ranges and other sets are left out.
        return [ns('router', f'nft -t list table {family} q_lite', False) for family in ('ip', 'ip6')]

    def lose(title, want, command):
        expect(f'Lite, {title}', ask(**WEB), want | FOUR)
        before = rules()
        # The page still says that everything works.
        ns('router', command)
        gone = {'world tcp': CLIENT6, 'world udp': CLIENT6}
        if command == everything:
            gone |= {'four tcp': CLIENT4, 'four udp': CLIENT4}
        expect('  the rules are gone', ask(**WEB), gone)
        for _ in range(45):
            time.sleep(1)
            if rules() == before:
                break
        time.sleep(3)
        # The kernel forwards mainland traffic again, too: it still comes from the client.
        expect('  lost rules come back', ask(**WEB), want | FOUR)
        assert service.status() == 'running'
        service.stop()

    # Stopping the firewall of OpenWrt clears everything, not only its own table.
    everything, six = 'nft flush ruleset', 'nft delete table ip6 q_lite'
    assert service.start(ipv6='auto') == 'proxy'
    check_dual_path('Lite auto')
    service.stop()
    assert service.start() == 'block' and (RUN / 'lan6').exists()
    lose('block', none, everything)
    assert service.start(ipv6='direct') == 'direct'
    lose('direct', {'world tcp': CLIENT6, 'world udp': CLIENT6}, everything)
    ns('router', 'sysctl -qw net.ipv6.conf.lo.disable_ipv6=1')
    for mode in ('block', 'proxy'):
        assert service.start(ipv6=mode) == 'block' and not (RUN / 'lan6').exists()
        lose(f'{mode} without listeners', none, six)
    ns('router', 'sysctl -qw net.ipv6.conf.lo.disable_ipv6=0')
    # The core cannot have the listeners, so the service goes on without them.
    core = LIB / 'xray'
    core.rename(LIB / 'xray.real')
    core.write_text(f'#!/bin/sh\n! grep -q "{OWN}" {RUN}/config.json || exit 1\nexec {LIB}/xray.real "$@"\n')
    core.chmod(0o755)
    assert service.start() == 'block' and not (RUN / 'lan6').exists()
    lose('a core without IPv6', none, six)
    (LIB / 'xray.real').replace(core)
    (LIB / 'full').touch()


def main(control, xray):
    tmp = tempfile.mkdtemp()
    build()
    start_servers()
    service = Service(install(control, xray, tmp), start_node(xray, tmp))
    dns = dict(DNS, **{'link-local': ('dns', link_local(), WORLD_NAME, 1), 'link-local tcp': ('dns', link_local(), WORLD_NAME, 1, True)})
    from_outside = {'in tcp': ('tcp', CLIENT6, 5000), 'in udp': ('udp', CLIENT6, 5000)}
    inside = {k: '2001:db8:2::1' for k in from_outside}
    # Both DNS transports and both LAN address families must see the same decision.
    answers = {'router a': WORLD4, 'router tcp': WORLD4, 'cn a': CN4, 'other server': WORLD4,
               'four': WORLD4, 'link-local': WORLD4, 'link-local tcp': WORLD4}
    v4_only = answers | {'router aaaa': 'none', 'four aaaa': 'none', 'tcp aaaa': 'none'}
    dual = answers | {'router aaaa': WORLD6, 'four aaaa': WORLD6, 'tcp aaaa': WORLD6,
                      'cn aaaa': CN6, 'four cn aaaa': CN6}
    straight = {'cn tcp': CLIENT6, 'cn udp': CLIENT6, 'cn quic': CLIENT6}
    none = {k: 'refused' for k in ('cn tcp', 'cn udp', 'cn quic', 'world tcp', 'world udp', 'world quic')}
    secret = {'own tcp': ('tcp', OWN, 19531, 2), 'own dns': ('tcp', OWN, 19532, 2), 'own udp': ('udp', OWN, 19534, 2)}

    expect('no service: IPv6 goes out directly', ask(**WEB), {'world tcp': CLIENT6, 'world udp': CLIENT6})

    def common():
        expect('  connections from outside still work', ask('internet', **from_outside), inside)
        expect('  the listeners cannot be reached directly', ask(**secret), {k: 'silent' for k in secret})

    assert service.start() == 'block', service.ipv6()
    expect('block', ask(**WEB), none | FOUR)
    expect('  DNS over IPv6 gets the same answers', ask(**dns), v4_only | {'cn aaaa': 'none', 'four cn aaaa': 'none'})
    common()
    service.stop()

    assert service.start(ipv6='direct') == 'direct'
    expect('direct', ask(**WEB, **dns), {'world tcp': CLIENT6, 'world udp': CLIENT6, 'router a': '192.0.2.53', 'four': WORLD4})
    service.stop()

    assert service.start(ipv6='proxy') == 'proxy', service.ipv6()
    expect('proxy', ask(**WEB), straight | FOUR | {'world tcp': NODE6, 'world udp': NODE6, 'world quic': 'refused'})
    expect('  DNS', ask(**dns), dual)
    check_dual_path('proxy', server=LAN6)
    common()
    # Something clears our rules, as a restart of the firewall may do.
    ns('router', 'nft delete table ip6 q_lite')
    time.sleep(12)
    expect('  lost rules come back', ask(**WEB, **dns), straight | FOUR | dual | {'world tcp': NODE6, 'world udp': NODE6})
    # Another start of the core, now with a server that has lost IPv6.
    ns('node', 'ip -6 route del default')

    def again():
        (RUN / 'again').write_text('')
        time.sleep(1)
        for _ in range(300):
            time.sleep(0.1)
            if not (RUN / 'again').exists() and service.status() == 'running':
                return service.ipv6()
        raise AssertionError('no restart')
    assert again() == 'node'
    expect('  a server without IPv6: refused, while mainland addresses work', ask(**WEB, **dns), straight | FOUR | v4_only | {'world tcp': 'refused', 'world udp': 'refused', 'cn aaaa': CN6})
    ns('node', 'ip -6 route add default via 2001:db8:7::1')
    assert again() == 'proxy'
    whole = straight | {'four tcp': NODE4, 'world tcp': NODE6, 'world udp': NODE6}
    expect('  and with IPv6 again', ask(**WEB, **dns), whole | FOUR | dual)
    # A restart of the network takes the address of the listeners away. Choosing another
    # node right then must not end the service.
    ns('router', 'ip link set lo down; ip link set lo up')
    assert again() == 'proxy'
    expect('  a lost address', ask(**WEB, **dns), whole | dual)
    ns('router', 'ip link set lo down; ip link set lo up')
    time.sleep(12)
    expect('  and once more, without a new start', ask(**WEB, **dns), whole | dual)
    # The LAN goes away for a while, and comes back as another device. The listeners
    # belong to one device. Choosing a node meanwhile must not end the service.
    ns('router', 'ip link del br-lan')
    time.sleep(12)
    (RUN / 'again').write_text('')
    time.sleep(8)
    assert service.proc.poll() is None
    ns('router', f'ip link add br-lan type bridge; ip link set router-client master br-lan; ip link set br-lan up; ip addr add {LAN4}/24 dev br-lan; ip -6 addr add {LAN6}/64 dev br-lan nodad')
    index = ns('router', 'cat /sys/class/net/br-lan/ifindex').strip()
    for _ in range(60):
        time.sleep(1)
        if (RUN / 'lan6').exists() and (RUN / 'lan6').read_text().split()[1] == index and not (RUN / 'again').exists() and service.status() == 'running' and service.ipv6() == 'proxy':
            break
    expect('  another LAN device', ask(**WEB, **dns), whole | dual)
    service.stop()

    assert service.start(ipv6='proxy', quic=True) == 'proxy'
    expect('proxy with QUIC allowed', ask(**WEB), straight | {'world quic': NODE6, 'world udp': NODE6})
    service.stop()
    assert service.start(ipv6='proxy', udp=False) == 'tcp'
    expect('proxy without UDP', ask(**WEB, **dns), straight | dual | {'world tcp': NODE6, 'world udp': 'refused', 'world quic': 'refused'})
    service.stop()
    assert service.start(ipv6='proxy', mode='global') == 'proxy'
    expect('global', ask(**WEB, **dns), {'cn tcp': NODE6, 'cn udp': NODE6, 'cn quic': 'refused', 'world tcp': NODE6, 'world udp': NODE6, 'cn aaaa': WORLD6, 'cn a': WORLD4, 'router aaaa': WORLD6, 'four aaaa': WORLD6})
    service.stop()
    # With a name on the proxy list the kernel has to keep off, and Xray sends mainland
    # traffic out from the router.
    assert service.start(ipv6='proxy', proxy='a.test', direct=WORLD6) == 'proxy'
    expect('own lists', ask(**WEB, **dns), {'cn tcp': ROUTER_WAN6, 'cn udp': ROUTER_WAN6, 'world tcp': ROUTER_WAN6, 'cn aaaa': CN6})
    service.stop()
    assert service.start(ipv6='proxy', proxy=CN6 + '/64') == 'proxy'
    expect('an IPv6 range on the proxy list', ask(**WEB), {'cn tcp': NODE6, 'cn udp': NODE6, 'world tcp': NODE6})
    service.stop()

    # A server without IPv6 does not matter while nothing uses the proxy.
    ns('node', 'ip -6 route del default')
    assert service.start(ipv6='proxy', mode='custom', fallback='direct') == 'proxy'
    expect('custom, all direct', ask(**WEB, **dns), {'cn tcp': ROUTER_WAN6, 'world tcp': ROUTER_WAN6, 'world udp': ROUTER_WAN6, 'router aaaa': CN6})
    service.stop()
    # The service asks a refused node again from time to time.
    assert service.start(ipv6='proxy') == 'node'
    ns('router', f'{LIB}/control follow6')
    wait_for_node(service, 'node', NODE4)
    ns('node', 'ip -6 route add default via 2001:db8:7::1')
    ns('router', f'{LIB}/control follow6')
    wait_for_node(service, 'proxy', NODE4)
    expect('a server that got IPv6 later', ask(**WEB, **dns), whole | FOUR | dual)
    service.stop()

    # Access is opt-in. A working secondary LAN never joins by discovery.
    guest = {'four tcp': GUEST4, 'four udp': GUEST4, 'world tcp': GUEST6, 'world udp': GUEST6}
    assert service.start(ipv6='auto') == 'proxy'
    expect('unselected guest', ask('guest', **WEB), guest)
    check_dual_path('Full auto')
    ns('node', 'ip -6 route del default')
    ns('router', f'{LIB}/control follow6')
    wait_for_node(service, 'node', NODE4)
    expect('auto when the node loses IPv6', ask(**WEB, **dns), straight | FOUR | v4_only |
           {'world tcp': 'refused', 'world udp': 'refused', 'cn aaaa': CN6})
    ns('node', 'ip -6 route add default via 2001:db8:7::1')
    ns('router', f'{LIB}/control follow6')
    wait_for_node(service, 'proxy', NODE4)
    check_dual_path('auto after recovery')

    # Change the actual REALITY endpoint, without restarting the supervisor.
    other = start_node(xray, tmp, 'node4', V4_ONLY_NODE)
    second = service.rpc(action='saveNode', node=other)['focus']
    assert service.rpc(action='use', id=second)['restarting']
    wait_for_node(service, 'node', V4_ONLY_NODE)
    expect('switch to IPv4-only node', ask(**dns), v4_only | {'cn aaaa': CN6})
    assert service.rpc(action='use', id=service.id)['restarting']
    wait_for_node(service, 'proxy', NODE4)
    check_dual_path('switch back to dual-stack node')
    service.stop()

    # Share only the selected links, including DNS replies to link-local clients.
    assert service.start(ipv6='auto', lans='lan guest') == 'proxy', service.ipv6()
    assert (RUN / 'devices').read_text().split() == ['br-lan', 'router-guest']
    check_dual_path('selected guest', 'guest', GATE4)
    local = re.search(r'inet6 (fe80::\S+)/', ns('router', 'ip -6 addr show dev router-guest'))[1] + '%guest-router'
    expect('selected guest', ask('guest', **WEB, local=('dns', local, WORLD_NAME, 1), gateway=('dns', GATE4, WORLD_NAME, 1)),
           {'four tcp': NODE4, 'four udp': NODE4, 'world tcp': NODE6, 'world udp': NODE6, 'local': WORLD4, 'gateway': WORLD4})
    service.stop()

    # The MAC overrides both guest prefixes. An exact default overrides the
    # following prefix on IPv6, while IPv4 is always proxied (including CN).
    mac = ns('guest', 'cat /sys/class/net/guest-router/address').strip()
    clients = f'{mac} direct\n{CLIENT6} default\n2001:db8::/32 global\n192.168.0.0/16 global'
    assert service.start(ipv6='auto', lans='lan guest', clients=clients) == 'proxy', service.ipv6()
    forced = {'four tcp': NODE4, 'four udp': NODE4, 'four cn': NODE4, 'udp cn': NODE4, 'world tcp': NODE6, 'world udp': NODE6}
    cn_udp = {'udp cn': ('udp', CN4, 5000)}
    expect('ordered IPv4 / IPv6 policy', ask(**WEB, **cn_udp), forced | straight)
    expect('direct by MAC', ask('guest', **WEB), guest | {'world quic': GUEST6})
    ports = {'tcp': ('tcp', LAN4, 19536, 2), 'udp': ('udp', LAN4, 19537, 2), 'tcp6': ('tcp', OWN, 19536, 2), 'udp6': ('udp', OWN, 19537, 2)}
    expect('internal policy listeners', ask(**ports), {k: 'silent' for k in ports})
    # Deleting only a rule or route must trigger repairs with the same policy.
    ns('router', 'ip -4 rule del pref 109; ip -6 route del local ::/0 dev lo table 19534')
    time.sleep(12)
    assert '109:' in ns('router', 'ip -4 rule') and 'dev lo' in ns('router', 'ip -6 route show table 19534')
    expect('UDP route repair', ask(**WEB, **cn_udp), forced | straight)
    service.stop()

    assert service.start(ipv6='auto', clients=f'{CLIENT6} global\n{CLIENT4} direct') == 'proxy'
    expect('IPv6 global and IPv4 direct', ask(**WEB), {'cn tcp': NODE6, 'cn udp': NODE6, 'four tcp': CLIENT4, 'four udp': CLIENT4})
    service.stop()

    lite(service, none)

    # TPROXY for ip6tables only, as on many routers.
    ns('router', 'nft flush ruleset; rmmod nft_tproxy', False)
    Path('/etc/modprobe.d/q-lite-test.conf').write_text('install nft_tproxy /bin/false\n')
    assert service.start(ipv6='proxy') == 'proxy' and (RUN / 'udp6').read_text() == 'br-lan\n', 'needs nft_tproxy as a module'
    expect('TPROXY from ip6tables', ask(**WEB, **dns), straight | FOUR | dual | {'world tcp': NODE6, 'world udp': NODE6, 'world quic': 'refused'})
    ns('router', 'ip6tables -t mangle -F PREROUTING')
    time.sleep(12)
    expect('  a lost rule comes back', ask(**WEB), straight | FOUR | {'world udp': NODE6})
    BUSY.touch()
    ns('router', 'nft delete table ip6 q_lite')
    time.sleep(12)
    BUSY.unlink()
    time.sleep(15)
    expect('  lost rules while ip6tables was busy', ask(**WEB, **dns), whole | FOUR | dual)
    service.stop()
    Path('/etc/modprobe.d/q-lite-test.conf').unlink()

    # When the bridge runs the packets through ip6tables, no listener would get them.
    sh('modprobe br_netfilter', False)
    ns('router', 'sysctl -qw net.bridge.bridge-nf-call-ip6tables=0 net.bridge.bridge-nf-call-iptables=0')
    refused = {'router a': 'refused', 'router tcp': 'refused', 'link-local': 'refused', 'link-local tcp': 'refused',
               'four': WORLD4, 'four aaaa': 'none', 'four cn aaaa': 'none'}

    def no_dns():
        expect('  DNS over IPv6 is refused', ask(**{k: dns[k] for k in refused}), refused)
    assert service.start(ipv6='proxy') == 'proxy'
    ns('router', 'sysctl -qw net.bridge.bridge-nf-call-ip6tables=1')
    time.sleep(12)
    assert service.ipv6() == 'block'
    expect('bridge filtering comes on', ask(**WEB), none | FOUR)
    no_dns()
    service.stop()
    assert service.start(ipv6='proxy') == 'block', service.ipv6()
    expect('bridge filtering', ask(**WEB), none | FOUR)
    no_dns()
    service.stop()
    ns('router', 'sysctl -qw net.bridge.bridge-nf-call-ip6tables=0')

    # IPv6 is off on lo, so there can be no listener. Clients have to ask over IPv4.
    ns('router', 'sysctl -qw net.ipv6.conf.lo.disable_ipv6=1')
    for mode in ('block', 'proxy', 'auto'):
        assert service.start(ipv6=mode) == 'block'
        expect(f'{mode} without listeners', ask(**WEB), none | FOUR)
        no_dns()
        service.stop()
    ns('router', 'sysctl -qw net.ipv6.conf.lo.disable_ipv6=0')

    # Old firmware without nft.
    for name in ('ip', 'iptables', 'sh', 'cat', 'awk', 'ls', 'grep', 'sed', 'sleep', 'date', 'rm', 'mv', 'cp', 'mkdir', 'tail', 'env', 'cmp', 'touch', 'ps', 'kill'):
        found = shutil.which(name)
        Path(service.stubs, name).symlink_to(found) if found else None
    BUSY_ONCE.touch()
    service.start(path=str(service.stubs))
    time.sleep(12)
    assert service.ipv6() == 'block' and not BUSY_ONCE.exists(), service.ipv6()
    expect('ip6tables was busy at the start', ask(**WEB), none | {'four tcp': NODE4})
    service.stop()
    for mode in ('block', 'proxy'):
        assert service.start(path=str(service.stubs), ipv6=mode) == 'block', service.ipv6()
        expect(f'{mode} with ip6tables only', ask(**WEB), none | {'four tcp': NODE4})
        no_dns()
        expect('  connections from outside still work', ask('internet', **from_outside), inside)
        ns('router', 'ip6tables -F; ip6tables -X')
        time.sleep(12)
        expect('  lost rules come back', ask(**WEB), none)
        service.stop()
    Path(service.stubs, 'ip6tables').unlink()
    for mode in ('block', 'auto'):
        assert service.start(path=str(service.stubs), ipv6=mode) == 'unprotected'
        # No IPv6 firewall means that literal IPv6 connections bypass Q Lite.
        # The surviving IPv4 resolver must not advertise those routes.
        expect(f'{mode}, neither tool: IPv4 stays up', ask(**WEB, **dns),
               {'world tcp': CLIENT6, 'four tcp': NODE4, 'four': WORLD4, 'four aaaa': 'none', 'four cn aaaa': 'none'})
        service.stop()
    print('all ok')


if __name__ == '__main__':
    if sys.argv[1] == 'serve':
        servers(sys.argv[2])
    elif sys.argv[1] == 'client':
        client(json.loads(sys.argv[2]))
    else:
        try:
            main(*sys.argv[1:])
        finally:
            sh('for n in client guest router internet node node4; do ip netns pids $n | xargs -r kill; ip netns del $n; done', False)
