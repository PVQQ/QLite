"""Mac / Linux LAN checks. Only numerical counters leave the router via SSH."""
import argparse
from concurrent.futures import ThreadPoolExecutor
import ipaddress
import os
from pathlib import Path
import re
import shlex
import socket
import statistics
import struct
import subprocess as sp
import sys
import time

SNAP = r"""
set -eu
[ -x /usr/lib/q-lite/control ] && [ "$(cat /var/run/q-lite/status)" = running ] || exit 5
nft list chain ip q_lite prerouting >/dev/null 2>&1 || iptables -t nat -S Q_LITE_NAT >/dev/null 2>&1 || exit 6
snap() {
 awk '/^cpu /{print "CPU",$2+$3+$4+$5+$6+$7+$8+$9,$5,$8}' /proc/stat
 awk '$1=="MemAvailable:"{print "MEM",$2}' /proc/meminfo
 awk '/^Tcp:|^Udp:/ {
   if ($2 !~ /^[0-9]+$/) {for(i=2;i<=NF;i++) k[$1,i]=$i}
   else for(i=2;i<=NF;i++) if(k[$1,i]~/^(OutSegs|RetransSegs|InErrors|RcvbufErrors|SndbufErrors|InDatagrams|OutDatagrams)$/) print substr($1,1,3) k[$1,i],$i
 }' /proc/net/snmp
 awk 'NR>2&&$1!="lo:"{rx+=$4+$5;tx+=$12+$13}END{print "IF",rx+0,tx+0}' /proc/net/dev
 # /proc stores the address in native byte order. Older builds lack the LAN marker.
 lan=$(cat /var/run/q-lite/lan 2>/dev/null || :)
 udp=0
 if [ -s /var/run/q-lite/udp ]; then udp=1;fi
 awk -v lan="$lan" -v udp="$udp" '
  BEGIN {
    if (split(lan,b,"[.]")==4) {
      be=sprintf("%02X%02X%02X%02X",b[1],b[2],b[3],b[4])
      le=sprintf("%02X%02X%02X%02X",b[4],b[3],b[2],b[1])
    }
  }
  $2 ~ /:4C4[CE]$/ {
    split($2,addr,":")
    if (lan!="" && addr[1]!=be && addr[1]!=le) next
    count[addr[2]]++;drops[addr[2]]=$NF
  }
  END {
    if(udp && count["4C4E"]==1) print "UdpProxyDrops",drops["4C4E"]
    if(count["4C4C"]==1) print "UdpDnsDrops",drops["4C4C"]
  }' /proc/net/udp
 echo UDP "$udp"
 if command -v iw >/dev/null;then
  for dev in $(iw dev 2>/dev/null|awk '/Interface/{d=$2}/type managed/{print d}'); do
   iw dev "$dev" station dump 2>/dev/null | awk '/tx packets:/{a+=$3}/tx retries:/{b+=$3}/tx failed:/{c+=$3}/signal:/{s=$2}END{if(s)print "WIFI",a+0,b+0,c+0,s}'
  done
 fi
 echo READY
}
snap
read -r end
snap
"""


def snapshot(proc):
    info = {}
    for line in proc.stdout:
        if line.strip() == 'READY':
            return info
        if re.fullmatch(r'[A-Za-z]+(?: -?\d+)+\n', line):
            key, *values = line.split()
            info[key] = list(map(int, values))
    raise SystemExit("无法读取计数，请检查 SSH、Q Lite 运行状态和防火墙。")


def read_exact(sock, n):
    out = b''
    while len(out) < n:
        part = sock.recv(n - len(out))
        if not part:
            raise OSError()
        out += part
    return out


def dns(router, host, tcp=False):
    tid = os.urandom(2)
    q = tid + bytes.fromhex('0100 0001 0000 0000 0000')
    q += b''.join(bytes([len(label)]) + label.encode('ascii') for label in host.split('.'))
    q += bytes.fromhex('00 0001 0001')
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM if tcp else socket.SOCK_DGRAM) as s:
        s.settimeout(5)
        s.connect((router, 53))
        if tcp:
            s.sendall(struct.pack('!H', len(q)) + q)
            data = read_exact(s, struct.unpack('!H', read_exact(s, 2))[0])
        else:
            s.send(q)
            data = s.recv(4096)
        if len(data) < 12 or data[:2] != tid or not data[2] & 128 or data[3] & 15 or data[6:8] == b'\0\0':
            raise OSError()


def page(host, path, fixed=False):
    args = ['curl', '-q', '-4', '-fsS', '--noproxy', '*', '--max-time', '8',
            '--output', os.devnull, '--write-out', '%{http_code}']
    if fixed:
        args += ['--resolve', host + ':443:1.1.1.1']
    r = sp.run(args + ['https://' + host + path], capture_output=True, timeout=10)
    if r.returncode or not r.stdout.startswith((b'2', b'3')):
        raise OSError()


def measure(label, calls):
    ok = []
    for check in calls:
        then = time.monotonic()
        try:
            check()
        except (OSError, sp.TimeoutExpired):
            continue
        ok.append(round((time.monotonic() - then) * 1000))
    detail = ' median=%dms max=%dms' % (statistics.median(ok), max(ok)) if ok else ''
    return '%s %d/%d%s' % (label, len(ok), len(calls), detail)


def stun():
    # A binding response is discarded after validating its transaction ID.
    try:
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
            sock.settimeout(2)
            sock.connect(('stun.cloudflare.com', 3478))

            def once():
                tid = os.urandom(12)
                sock.send(bytes.fromhex('0001 0000 2112a442') + tid)
                deadline = time.monotonic() + 2
                while True:
                    remaining = deadline - time.monotonic()
                    if remaining <= 0:
                        raise TimeoutError()
                    sock.settimeout(remaining)
                    reply = sock.recv(2048)
                    if reply[8:20] != tid:
                        continue  # Late response to an earlier request.
                    if reply[:2] != b'\x01\x01' or reply[4:8] != bytes.fromhex('2112a442'):
                        raise OSError()
                    return
            return measure('STUN_UDP3478', [once] * 8)
    except OSError:
        return 'STUN_UDP3478 unavailable'


def summary(a, b):
    lines = []
    for key in sorted(a.keys() & b.keys()):
        x, y = a[key], b[key]
        if len(x) != len(y):
            continue
        delta = [v - u for u, v in zip(x, y)]
        if key == 'MEM':
            lines.append('MemAvailable_KiB %d -> %d' % (x[0], y[0]))
        elif key == 'CPU' and delta[0] > 0:
            lines.append('CPU %.1f%% softirq %.1f%%' % (100 - delta[1]*100/delta[0], delta[2]*100/delta[0]))
        elif key == 'UDP':
            lines.append('TPROXY_marker %d' % y[0])
        elif key == 'WIFI':
            lines.append('WiFi tx=%d retries=%d failed=%d signal=%ddBm' % (*delta[:3], y[3]))
        elif key == 'IF':
            lines.append('Interface errors+drops rx=%d tx=%d' % tuple(delta))
        elif key in ('UdpProxyDrops', 'UdpDnsDrops'):
            lines.append('%s %d -> %d' % (key, x[0], y[0]))
        elif key.startswith(('Tcp', 'Udp')):
            lines.append(key + ' +' + str(delta[0]))
    return lines


def save_report(lines, load):
    name = 'qlite-' + ('load-' if load else 'idle-') + time.strftime('%Y%m%d-%H%M%S')
    folders = [Path.home() / 'Downloads', Path.cwd()] if sys.platform == 'darwin' else [Path.cwd()]
    for folder in folders:
        try:
            folder.mkdir(exist_ok=True)
            for i in range(100):
                out = folder / (name + ('-' + str(i) if i else '') + '.txt')
                try:
                    with out.open('x', encoding='utf8') as file:
                        file.write('\n'.join(lines) + '\n')
                    return out
                except FileExistsError:
                    continue
        except OSError:
            continue
    sys.exit('无法写入报告，可复制上方统计结果。')


def main():
    p = argparse.ArgumentParser()
    p.add_argument('router', nargs='?', help='Router LAN IPv4')
    p.add_argument('--port', type=int, default=22)
    p.add_argument('--load', action='store_true', help='只观察 60 秒，期间可自行测速')
    args = p.parse_args()
    try:
        addr = ipaddress.IPv4Address(args.router or input('路由器局域网 IPv4 > ').strip())
        if not any(addr in ipaddress.ip_network(net) for net in ('10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16')) or not 0 < args.port < 65536:
            raise ValueError()
    except ValueError:
        p.error('请填写局域网地址和有效的 SSH 端口')
    router = str(addr)
    if sys.platform == 'darwin':
        route = sp.run(['/sbin/route', '-n', 'get', '1.1.1.1'], capture_output=True, text=True)
        if not re.search(r'gateway:\s+' + re.escape(router) + r'\s', route.stdout):
            sys.exit('Mac 到测试地址的网关不是这台路由器。请检查 Wi-Fi、网线和本机 VPN。')
    elif sys.platform.startswith('linux'):
        try:
            route = sp.run(['ip', '-4', 'route', 'get', '1.1.1.1'], capture_output=True, text=True)
        except FileNotFoundError:
            sys.exit('缺少 ip 命令，无法确认默认网关。')
        if not re.search(r'\bvia\s+' + re.escape(router) + r'\s', route.stdout):
            sys.exit('到测试地址的网关不是这台路由器。请检查网络和本机 VPN。')
    cmd = ['ssh', '-T', '-p', str(args.port), '-o', 'ConnectTimeout=10', '-o', 'ClearAllForwardings=yes',
           '-o', 'ForwardAgent=no', 'root@' + router, 'sh -c ' + shlex.quote(SNAP)]
    with sp.Popen(cmd, text=True, stdin=sp.PIPE, stdout=sp.PIPE) as ssh:
        a = snapshot(ssh)
        lines = ['Q Lite LAN probe 1 ' + ('load' if args.load else 'idle')]
        if args.load:
            print('现在开始 Cloudflare 测速，60 秒后结束采样。', flush=True)
            time.sleep(60)
        else:
            print('正在检查 DNS、HTTPS、UDP，约需 15–60 秒。', flush=True)
            names = ['www.google.com', 'www.cloudflare.com', 'www.apple.com', 'example.org']
            jobs = [
                lambda: measure('DNS_UDP', [lambda n=n: dns(router, n) for n in names]),
                lambda: measure('DNS_TCP', [lambda n=n: dns(router, n, True) for n in reversed(names)]),
                lambda: measure('HTTPS_fixed', [lambda: page('one.one.one.one', '/', True)] * 4),
                lambda: measure('HTTPS_system', [lambda: page('www.google.com', '/generate_204'),
                                                 lambda: page('www.cloudflare.com', '/cdn-cgi/trace')] * 2),
                stun if a.get('UDP') == [1] else lambda: 'STUN_UDP3478 skipped (UDP proxy off)'
            ]
            with ThreadPoolExecutor(max_workers=3) as pool:
                for result in pool.map(lambda f: f(), jobs):
                    lines.append(result)
                    print(result, flush=True)
        ssh.stdin.write('end\n')
        ssh.stdin.flush()
        b = snapshot(ssh)
    lines.extend(summary(a, b))
    print('\n'.join(summary(a, b)))
    print('报告已保存', save_report(lines, args.load))


if __name__ == '__main__':
    main()
