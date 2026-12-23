"""Run the service script with stub commands to check the DNS probe and restart."""
from pathlib import Path
import os
import re
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time

script = (Path(__file__).resolve().parents[1] / 'root/usr/lib/q-lite/run').read_text()
# The stand-ins below are plain files. Those in /proc/sys answer the first read only,
# and the shell's read takes single bytes.
assert not re.search(r'\bread\b[^\n]*<"?/proc/sys', script)
log = 'echo "${0##*/} $*" >>"$LOG"\n'
stubs = {
    'bin/ubus': 'echo {}\n',
    'bin/jsonfilter': 'case "$*" in *l3_device*) echo br-lan;; *) echo 127.0.0.1;; esac\n',
    # With LOSE=once, the rules are missing until they are set a second time, as after
    # a restart of fw3. With LOSE=always they cannot be set again.
    'lib/firewall': log.replace('echo', '[ "$1" = check ] || echo') + 'case "$1" in up) [ "$LOSE" != always ] || [ "$(grep -c "firewall up" "$LOG")" = 1 ] || exit 1; exit "$UP";; down) [ "$LOSE" != signal ] || ! grep -q "firewall up" "$LOG" || kill -USR1 "$PPID";; check) case "$LOSE" in once) [ "$(grep -c "firewall up" "$LOG")" -ge 2 ];; always) exit 1;; esac;; esac\n',
    'lib/control': log + 'case "$1" in render) [ "${3-}" = tcp ] && DNS=tcp; echo "/rules true false 0 $DNS ${FAILOVER:-false}";; probe) exit "$PROBE";; esac\n',
}
# Holds the real ports, so a core that is still running makes the next one fail.
core = """#!/usr/bin/env python3
import os, signal, socket
open(os.environ['LOG'], 'a').write('xray\\n')
keep = []
for kind, ports in ((socket.SOCK_STREAM, (19531, 19532, 19533)), (socket.SOCK_DGRAM, (19532, 19534))):
    for port in ports:
        s = socket.socket(socket.AF_INET, kind)
        if kind == socket.SOCK_STREAM:
            s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        s.bind(('127.0.0.1', port))
        if kind == socket.SOCK_STREAM:
            s.listen()
        keep.append(s)
signal.pause()
"""


def ports_free():
    import errno
    for kind, ports in ((socket.SOCK_STREAM, (19531, 19532, 19533)), (socket.SOCK_DGRAM, (19532, 19534))):
        for port in ports:
            with socket.socket(socket.AF_INET, kind) as s:
                if kind == socket.SOCK_STREAM:
                    s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
                # The killed mock core may still be releasing its sockets.
                deadline = time.monotonic() + 2
                while True:
                    try:
                        s.bind(('127.0.0.1', port))
                        break
                    except OSError as exc:
                        if exc.errno != errno.EADDRINUSE:
                            raise
                        if time.monotonic() < deadline:
                            time.sleep(0.05)
                            continue
                        sys.exit(f'tests/service.py needs port {port}, which another process is using')


def shells(group):
    """Processes of this service that still run the script."""
    out = subprocess.run(['ps', '-eo', 'pgid=,args='], capture_output=True, text=True, check=True).stdout
    return [line for line in out.splitlines() if line.split()[0] == str(group) and line.endswith('/run manual')]


def check(proc, state, events, case, wait, kill, during=None):
    status = ''
    for _ in range(150):
        time.sleep(0.1)
        status = (state / 'status').read_text().strip() if (state / 'status').exists() else ''
        if status == 'running' or proc.poll() is not None:
            break
    if proc.poll() is not None:
        # The service gave up. It must have cleaned up and named the reason.
        assert proc.returncode == 1 and not (state / 'pid').exists()
        return status, events.read_text().splitlines()
    assert status == 'running', (case, status, events.read_text())
    if during:
        during()
        status = 'running'
    try:
        proc.wait(wait or 0.01)
        return (state / 'status').read_text().strip(), events.read_text().splitlines()
    except subprocess.TimeoutExpired:
        pass
    assert (state / 'status').read_text().strip() == 'running', (case, 'later')
    mode, calls = (state / 'dns').read_text().strip(), events.read_text().splitlines()
    if kill:
        # The background check must end soon, although the service cannot tell it to.
        proc.kill()
        proc.wait()
        time.sleep(6)
        return shells(proc.pid), calls
    proc.send_signal(signal.SIGTERM)
    assert proc.wait(10) == 0
    time.sleep(0.2)
    assert not shells(proc.pid), (case, 'background check still running')
    assert not any((state / name).exists() for name in ('relay', 'servers.json', 'pid', 'lan', 'dns', 'config.json', 'cn.nft', 'standby', 'again', 'api', 'outbounds.json'))
    return mode, [c for c in calls if 'down' not in c]


usual = {'tcp_rmem': '4096\t131072\t6291456\n', 'tcp_wmem': '4096\t16384\t4194304\n'}


def windows(root):
    return {name: (root / 'net' / name).read_text().split() for name in usual}


def wide(limit='16777216'):
    return {name: [*value.split()[:2], limit] for name, value in usual.items()}


def run(dns, probe, up=0, lose='', full=True, iptables=False, wait=0, kill=False, failover=False, updates=False, memory=900000, before=None, during=None, after=None):
    ports_free()
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        for name, body in stubs.items():
            path = root / name
            path.parent.mkdir(exist_ok=True)
            path.write_text('#!/bin/sh\n' + body)
            path.chmod(0o755)
        (root / 'lib/xray').write_text(core)
        (root / 'lib/xray').chmod(0o755)
        path, state, events = root / 'run', root / 'state', root / 'log'
        if full:
            (root / 'lib/full').touch()
        if iptables:
            state.mkdir()
            (state / 'table').write_text('br-lan')
        path.write_text(script.replace('/usr/lib/q-lite', str(root / 'lib')).replace('/var/run/q-lite', str(state))
                        .replace('-ge 60', '-ge 1' if updates else '-ge 60').replace('sleep 30', 'sleep 2').replace('/proc/sys/net/ipv4', str(root / 'net')).replace('/proc/meminfo', str(root / 'meminfo')))
        (root / 'net').mkdir()
        for name, value in usual.items():
            (root / 'net' / name).write_text(value)
        (root / 'meminfo').write_text(f'MemTotal:         {memory} kB\nMemFree:          1000 kB\n')
        if before:
            state.mkdir()
            before(root)
        env = dict(os.environ, PATH=f'{root}/bin:{os.environ["PATH"]}', LOG=str(events), DNS=dns, PROBE=str(probe), UP=str(up), LOSE=lose, FAILOVER=str(failover).lower())
        proc = subprocess.Popen([*shell, str(path), 'manual'], env=env, stderr=subprocess.DEVNULL, start_new_session=True)
        try:
            got = check(proc, state, events, (dns, probe), wait, kill, during and (lambda: during(root)))
            left = after or (lambda root: {name: value.split() for name, value in usual.items()})
            assert windows(root) == left(root), (windows(root), 'after the service ended')
            return got
        finally:
            # A failed check must not leave a core behind that holds the ports.
            try:
                os.killpg(proc.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            proc.wait()


# Routers use BusyBox, which treats signals differently from other shells.
for shell in [['sh']] + ([['busybox', 'ash']] if shutil.which('busybox') else []):
    render, guard, up = 'control render 127.0.0.1', 'firewall guard br-lan 127.0.0.1 true false', 'firewall up br-lan 127.0.0.1 true false'
    # Traffic is taken over only after the probe, and never while a second core is starting.
    assert run('udp', 0) == ('udp', [render, guard, 'xray', 'control probe', up])
    assert run('udp', 1) == ('tcp-after-probe', [render, guard, 'xray', 'control probe', render + ' tcp', 'xray', up])
    for dns in ('tcp', 'off'):
        assert run(dns, 1) == (dns, [render, guard, 'xray', up]), dns
    # The reason for a refused start reaches the page.
    for code, status in ((43, 'tproxy'), (44, 'bridge'), (1, 'firewall'), (3, 'firewall'), (4, 'firewall')):
        got, calls = run('tcp', 0, up=code)
        assert got == status and calls[-1].startswith('firewall down'), (code, got, calls)
    # Rules cleared by a firewall restart come back while the same core keeps running.
    assert run('udp', 1, lose='once', wait=7) == ('tcp-after-probe', [render, guard, 'xray', 'control probe', render + ' tcp', 'xray', up, guard, up])
    assert run('tcp', 0, lose='once', wait=7) == ('tcp', [render, guard, 'xray', up, guard, up])
    assert run('tcp', 0, lose='once', wait=7, full=False) == ('tcp', [render, guard, 'xray', up])
    # Rules that cannot be restored end the service, and the page says why.
    # Firewall recovery still runs on Lite with iptables, but no optional tasks.
    assert run('tcp', 0, lose='once', wait=7, full=False, iptables=True, updates=True, failover=True) == (
        'tcp', [render, guard, 'xray', up, guard, up])
    got, calls = run('tcp', 0, lose='always', wait=25)
    assert got == 'firewall' and calls.count(up) == 5 and calls[-1].startswith('firewall down'), (got, calls)
    # A late message from the background check must not cut the cleanup short.
    assert run('tcp', 0, lose='signal')[0] == 'tcp'
    assert run('tcp', 0, kill=True, after=lambda root: wide())[0] == []

    # The TCP window limit is raised while the service runs, if there is enough memory.
    def expect(want):
        def during(root):
            assert windows(root) == want, (windows(root), want)
        return during

    def left_behind(root):
        # What a killed service leaves: its values, and the files with the old ones.
        for name, value in usual.items():
            (root / 'state' / name).write_text(value)
            (root / 'net' / name).write_text(' '.join(wide()[name]) + '\n')

    def changed(root):
        for name in usual:
            (root / 'net' / name).write_text(' '.join(wide('8388608')[name]) + '\n')

    def larger(root):
        for name in usual:
            (root / 'net' / name).write_text(' '.join(wide('33554432')[name]) + '\n')
    # Another node: the core starts again while the rules stay.
    def switch(times=1, signal_it=True, dns='udp'):
        def during(root):
            for _ in range(times):
                (root / 'state/again').write_text('')
                if signal_it:
                    os.kill(int((root / 'state/pid').read_text()), signal.SIGUSR1)
                before = (root / 'log').read_text().count('xray')
                for _ in range(120):
                    time.sleep(0.1)
                    if (root / 'log').read_text().count('xray') > before and (root / 'state/status').read_text() == 'running\n':
                        break
                else:
                    raise AssertionError((root / 'log').read_text())
                assert not (root / 'state/again').exists() and (root / 'state/dns').read_text() == dns + '\n'
        return during
    again = [render, 'xray', 'control probe']
    assert run('udp', 0, during=switch(3)) == ('udp', [render, guard, 'xray', 'control probe', up] + 3 * again)
    assert run('udp', 1, during=switch(dns='tcp-after-probe'))[1][-5:] == [*again, render + ' tcp', 'xray']
    # A lost signal only delays it.
    assert run('tcp', 0, during=switch(signal_it=False, dns='tcp')) == ('tcp', [render, guard, 'xray', up, render, 'xray'])

    # Model an existing nft set. A failed transaction leaves it untouched.
    def change_ranges(root):
        state = root / 'state'
        nft = root / 'bin/nft'
        nft.write_text("""#!/bin/sh
case "$*" in
    '-f -')
        read -r cmd
        if [ -e stuck ] && [ "${cmd#delete rule}" != "$cmd" ]; then { echo "$cmd"; cat; } >deleted; exit 0; fi
        [ "$cmd" = 'flush set ip q_lite cn' ] || exit 1
        read -r value
        [ "$value" = broken ] && exit 1
        echo "$value" >kernel;;
    'flush set ip q_lite cn')
        [ ! -e stuck ] || exit 1
        if [ -e busy ]; then rm busy; exit 1; fi
        : >kernel;;
    '-a list table ip q_lite')
        [ -e stuck ] || exit 1
        cat rules;;
    *) exit 1;;
esac
""")
        nft.chmod(0o755)
        (state / 'cn').write_text('tcp\n')
        (state / 'kernel').write_text('old\n')
        (state / 'cn.keep').write_text('old\n')
        for new in ('new', '', 'next', 'broken'):
            if new:
                (state / 'cn.nft').write_text(new + '\n')
            if new == 'broken':
                (state / 'busy').touch()
            switch(dns='tcp')(root)
            want = '' if new == 'broken' else new
            assert (state / 'kernel').read_text().strip() == want
            cache = state / 'cn.keep'
            assert (cache.read_text().strip() if cache.exists() else '') == want
        # The set never empties. Then the rules that use it go, all at once.
        (state / 'stuck').touch()
        (state / 'rules').write_text("""table ip q_lite { # handle 7
\tset cn { # handle 2
\t\ttype ipv4_addr
\t}
\tchain quic { # handle 3
\t\tip daddr @cn fib daddr . mark oif exists return # handle 11
\t\tiifname "br-lan" udp dport 443 reject # handle 12
\t}
\tchain prerouting { # handle 4
\t\tip daddr @cn return # handle 21
\t\tmeta l4proto tcp redirect to :19531 # handle 22
\t}
}
""")
        (state / 'cn.nft').write_text('broken\n')
        switch(dns='tcp')(root)
        assert (state / 'deleted').read_text() == 'delete rule ip q_lite quic handle 11\ndelete rule ip q_lite prerouting handle 21\n'
        assert not (state / 'cn').exists() and not (state / 'cn.keep').exists()
    run('tcp', 0, during=change_ranges)

    # Two in a row, the second while the first is still under way.
    def twice(root):
        for _ in range(2):
            (root / 'state/again').write_text('')
            os.kill(int((root / 'state/pid').read_text()), signal.SIGUSR1)
            time.sleep(0.4)
        time.sleep(9)
        assert not (root / 'state/again').exists() and (root / 'state/status').read_text() == 'running\n'
    assert run('tcp', 0, during=twice)[1].count('xray') in (2, 3)

    # Many choices at once. The last one must not be missed.
    def burst(root):
        for _ in range(12):
            (root / 'state/again').write_text('')
            os.kill(int((root / 'state/pid').read_text()), signal.SIGUSR1)
            time.sleep(0.15)
        last = (root / 'log').read_text().count(render)
        (root / 'state/again').write_text('')
        time.sleep(12)
        assert not (root / 'state/again').exists() and (root / 'state/status').read_text() == 'running\n'
        assert (root / 'log').read_text().count(render) > last
    run('tcp', 0, during=burst)

    def leftovers(root):
        for name in ('standby', 'again', 'lan', 'outbounds.json'):
            (root / 'state' / name).write_text('{}')
        (root / 'state/api').write_text('')
    assert run('tcp', 0, before=leftovers, wait=7) == ('tcp', [render, guard, 'xray', up])
    # Updates are looked at every five minutes, with the zone of the router.
    calls = run('tcp', 0, updates=True, wait=7)[1]
    assert sum(c.startswith('control auto ') for c in calls) in (1, 2) and re.fullmatch(r'control auto [+-]\d{4}', calls[-1]), calls[:20]
    assert not any('auto' in c for c in run('tcp', 0, updates=True, wait=5, full=False)[1])
    # Only with failover on is the node tested every half minute.
    got, calls = run('tcp', 0, failover=True, wait=5)
    assert got == 'tcp' and calls.count('control watch') == 2, calls
    assert 'control watch' not in run('tcp', 0, failover=True, wait=5, full=False)[1]
    plain = {name: value.split() for name, value in usual.items()}
    run('tcp', 0, during=expect(wide()))
    run('tcp', 0, during=expect(plain), memory=256000)
    run('tcp', 0, during=expect(plain), full=False)
    run('tcp', 0, during=expect(wide()), before=left_behind)
    # A limit that is higher already, or that somebody else sets meanwhile, stays.
    run('tcp', 0, during=expect(wide('33554432')), before=larger, after=lambda root: wide('33554432'))
    run('tcp', 0, during=changed, after=lambda root: wide('8388608'))
