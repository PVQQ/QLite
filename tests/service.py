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
    'bin/ubus': '[ ! -e missing ] || exit 1; echo {}\n',
    # The LAN is down while a file called nolan exists.
    'bin/ip': 'case "$*" in *"route show default"*) [ ! -e uplink ] || echo "default via 127.0.0.2 dev br-lan"; exit 0;; esac; [ -e nolan ] || echo "    inet 127.0.0.1/8 scope global br-lan"\n',
    'bin/jsonfilter': 'case "$*" in *l3_device*) if [ -e move ]; then echo br-guest; else echo br-lan; fi;; *) if [ -e move ]; then echo 127.0.0.2; else echo 127.0.0.1; fi;; esac\n',
    # With LOSE=once, the rules are missing until they are set a second time, as after
    # a restart of fw3. With LOSE=always they cannot be set again.
    'lib/firewall': log.replace('echo', '[ "$1" = check ] || echo') + 'case "$1" in up) [ "$LOSE" != always ] || [ "$(grep -c "firewall up" "$LOG")" = 1 ] || exit 1; exit "$UP";; down) [ "$LOSE" != signal ] || ! grep -q "firewall up" "$LOG" || kill -USR1 "$PPID";; check) case "$LOSE" in once) [ "$(grep -c "firewall up" "$LOG")" -ge 2 ];; always) exit 1;; esac;; esac\n',
    # SIX is the setting for IPv6. Without it the rest of the calls stay out of the log.
    # A file called no6 stands for a server without IPv6, and lost6 for lost rules.
    'lib/firewall6': """if [ -z "$SIX" ]; then
    case "$1" in listen) exit 1;; up) echo direct >ipv6;; down) rm -f ipv6;; esac
    exit
fi
[ "$1" = check ] || """ + log + """case "$1" in
listen) [ -z "$NOSIX" ] || exit 1; : >table6; echo "$2 $(cat number6 2>/dev/null)" >lan6;;
up) [ ! -e taken6 ] || { rm taken6; exit 4; }
    if [ "$3" = direct ]; then rm -f table6 lan6; else : >table6; fi
    if [ -f unprotected ]; then rm -f lan6; echo unprotected >ipv6; elif [ "$3" = auto ] || [ "$3" = proxy ]; then
        if [ -e lan6 ]; then
            if [ -e node6 ]; then echo proxy >ipv6; else echo node >ipv6; fi
        else echo block >ipv6; fi
    else echo "$3" >ipv6; fi;;
node) if [ -e lan6 ]; then
        if [ "$2" = true ]; then touch node6; echo proxy >ipv6; else rm -f node6; echo node >ipv6; fi
    fi;;
down) rm -f table6 lan6 ipv6 lost6;;
check) [ -e ipv6 ] && [ ! -e lost6 ];;
ranges) [ ! -e stuck6 ] || { rm stuck6; exit 1; };;
esac
""",
    'lib/control': 'if [ "$1" = lans ]; then echo "${LANS:-lan}"; exit 0; fi\n' + log + 'case "$1" in switch-done) [ ! -e failed ] && mv standby.pending standby;; switch-failed) rm -f standby.pending;; render) echo "$QLITE_DNS6" >mode6; [ "${3-}" = tcp ] && DNS=tcp; echo "/rules true false 0 $DNS ${FAILOVER:-false} ${SIX:-direct}";; probe) exit "$PROBE";; probe6) [ ! -e no6 ];; esac\n',
}
# Holds the real ports, so a core that is still running makes the next one fail.
core = """#!/usr/bin/env python3
import os, signal, socket, threading, time
open(os.environ['LOG'], 'a').write('xray\\n')
open("child.pid", "w").write(str(os.getpid()))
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
def late():
    time.sleep(1.5)
    s = socket.socket(socket.AF_INET6)
    s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    s.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 1)
    s.bind(('::1', 19532))
    open(os.environ['LOG'], 'a').write('xray six\\n')
    s.listen()
    keep.append(s)
if os.path.exists('lan6'):
    # The address of the listeners has gone.
    if os.path.exists('dead6') or (os.path.exists('deadDual') and os.environ.get('QLITE_DNS6') == 'dual'):
        raise SystemExit(1)
    threading.Thread(target=late, daemon=True).start()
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


def six_works():
    try:
        with socket.socket(socket.AF_INET6) as s:
            s.bind(('::1', 0))
        return True
    except OSError:
        print('no IPv6 here, so its part of tests/service.py was skipped')
        return False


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
    assert not any((state / name).exists() for name in ('core.pid', 'recheck6', 'lanlost', 'devices', 'clients', 'multi', 'standby.pending', 'relay', 'servers.json', 'pid', 'lan', 'dns', 'config.json', 'cn.nft', 'standby', 'again', 'api', 'outbounds.json', 'cn6.nft', 'lan6', 'table6', 'ipv6'))
    return mode, [c for c in calls if 'down' not in c]


usual = {'tcp_rmem': '4096\t131072\t6291456\n', 'tcp_wmem': '4096\t16384\t4194304\n'}


def windows(root):
    return {name: (root / 'net' / name).read_text().split() for name in usual}


def wide(limit='16777216'):
    return {name: [*value.split()[:2], limit] for name, value in usual.items()}


def run(dns, probe, up=0, six='', nosix='', lose='', full=True, iptables=False, wait=0, kill=False, failover=False, updates=False, memory=900000, before=None, during=None, after=None, custom=False):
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
        # BusyBox can prefer its own ip command over the one in PATH.
        assert script.startswith('#!/bin/sh\n')
        body = script.replace('step*5', 'step*1') if custom else script
        path.write_text(body.replace('#!/bin/sh\n', f'#!/bin/sh\nip() {{ {root}/bin/ip "$@"; }}\n', 1).replace('/usr/lib/q-lite', str(root / 'lib')).replace('/var/run/q-lite', str(state))
                        .replace('-ge 60', '-ge 1' if updates else '-ge 60').replace('sleep 30', 'sleep 2').replace('step=6', 'step=2').replace('/proc/sys/net/ipv4', str(root / 'net')).replace('/proc/meminfo', str(root / 'meminfo')))
        path.chmod(0o755)
        (root / 'net').mkdir()
        for name, value in usual.items():
            (root / 'net' / name).write_text(value)
        (root / 'meminfo').write_text(f'MemTotal:         {memory} kB\nMemFree:          1000 kB\n')
        if before:
            state.mkdir()
            before(root)
        env = dict(os.environ, PATH=f'{root}/bin:{os.environ["PATH"]}', LOG=str(events), LANS='guest' if custom else 'lan', DNS=dns, PROBE=str(probe), UP=str(up), SIX=six, NOSIX=nosix, LOSE=lose, FAILOVER=str(failover).lower())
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


def interrupted_switch():
    """Exercise the real procd stop handler after a killed supervisor."""
    init = (Path(__file__).resolve().parents[1] / 'root/etc/init.d/q-lite').read_text()
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        lib, state = root / 'lib', root / 'state'
        lib.mkdir()
        state.mkdir()
        handler = root / 'init'
        # A live owner should outlast the stop deadline, even in a fast test.
        handler.write_text(init.replace('/usr/lib/q-lite', str(lib)).replace('/var/run/q-lite', str(state))
                           .replace(' -lt 13', ' -lt 0') + '\nservice_stopped\n')
        for name in ('control', 'firewall', 'firewall6'):
            path = lib / name
            path.write_text('#!/bin/sh\necho "$*" >>actions\n' + (
                '[ ! -e broken ] && rm -f standby.pending\n' if name == 'control' else 'exit 0\n'))
            path.chmod(0o755)

        def stop():
            return subprocess.run([*shell, handler], cwd=state, timeout=8).returncode

        pid, pending = state / 'pid', state / 'standby.pending'
        (state / 'status').write_text('starting')
        pending.write_text('pending')
        (lib / 'run').write_text('while :; do sleep 1; done\n')
        owner = subprocess.Popen([*shell, lib / 'run', 'manual'], start_new_session=True)
        try:
            pid.write_text(f'{owner.pid}\n')
            assert stop() != 0 and pending.exists() and not (state / 'actions').exists()
        finally:
            os.killpg(owner.pid, signal.SIGKILL)
            owner.wait()
        # Orphaned marker with a reused PID. Never signal this process.
        pid.write_text(f'{os.getpid()}\n')
        marker = state / 'core.pid'
        marker.write_text(f"{os.getpid()} {Path(f'/proc/{os.getpid()}/stat').read_text().split()[21]}\n")
        assert stop() == 0 and not pending.exists() and not pid.exists() and not marker.exists()
        assert (state / 'actions').read_text().splitlines() == ['switch-failed', 'down', 'down']
        assert (state / 'status').read_text().strip() == 'off'
        # A damaged pending file cannot be decoded, but must not block restart.
        (state / 'broken').touch()
        pending.write_text('{')
        pid.write_text('bad\n')
        assert stop() == 0 and not pending.exists()

        # A binary with the correct executable and arguments still needs its
        # recorded start time to match before an orphan may be stopped.
        shutil.copy('/bin/sh', lib / 'xray')
        (state / 'run').write_text('while :; do sleep 1; done')
        child = subprocess.Popen([lib / 'xray', 'run', '-config', state / 'config.json'], cwd=state)
        try:
            stamp = Path(f'/proc/{child.pid}/stat').read_text().split()[21]
            marker.write_text(f'{child.pid} 0\n')
            assert stop() == 0 and child.poll() is None
            marker.write_text(f'{child.pid} {stamp}\n')
            assert stop() == 0 and child.wait(3) == -signal.SIGTERM
        finally:
            child.kill()
            child.wait()


# Routers use BusyBox, which treats signals differently from other shells.
for shell in [['sh']] + ([['busybox', 'ash']] if shutil.which('busybox') else []):
    interrupted_switch()
    render, guard, up = 'control render 127.0.0.1', 'firewall guard br-lan 127.0.0.1 true false', 'firewall up br-lan 127.0.0.1 true false'
    # Traffic is taken over only after the probe, and never while a second core is starting.
    assert run('udp', 0) == ('udp', [render, guard, 'xray', 'control probe', up])
    assert run('udp', 1) == ('tcp-after-probe', [render, guard, 'xray', 'control probe', render + ' tcp', 'xray', up])
    for dns in ('tcp', 'off'):
        assert run(dns, 1) == (dns, [render, guard, 'xray', up]), dns
    # The reason for a refused start reaches the page.
    for code, status in ((43, 'tproxy'), (44, 'bridge'), (45, 'policy'), (1, 'firewall'), (3, 'firewall'), (4, 'firewall')):
        got, calls = run('tcp', 0, up=code)
        assert got == status and calls[-1].startswith('firewall down'), (code, got, calls)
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
    # IPv6 is guarded before the config has listeners for it, and only then may the core
    # start. The rules follow once the core listens and the node has been asked.
    if six_works():
        listen, up6 = 'firewall6 listen br-lan', 'firewall6 up br-lan {} true false'
        assert run('tcp', 0, six='block') == ('tcp', [listen, render, guard, 'xray', 'xray six', up, up6.format('block')])
        reload6 = [render, 'xray', 'xray six']
        assert run('tcp', 0, six='proxy') == ('tcp', [listen, render, guard, 'xray', 'xray six', up, up6.format('proxy'), 'control probe6', 'firewall6 node true'] + reload6)
        # Without the guard there is nothing to ask, and the service runs all the same.
        assert run('tcp', 0, six='proxy', nosix='1') == ('tcp', [listen, render, guard, 'xray', up, up6.format('proxy')])
        # No name uses the proxy, so nobody needs the node.
        assert run('off', 0, six='proxy')[1][-5:] == [up6.format('proxy'), 'firewall6 node true'] + reload6

        def touch(*names):
            def before(root):
                for name in names:
                    (root / 'state' / name).touch()
            return before
        assert run('tcp', 0, six='auto', before=touch('no6'))[1][-5:] == ['control probe6', 'firewall6 node false'] + reload6
        if Path('/proc/net/if_inet6').exists():
            def unsafe(root):
                state = root / 'state'
                assert (state / 'ipv6').read_text().strip() == 'unprotected'
                assert not (state / 'lan6').exists()
                assert (state / 'mode6').read_text().strip() == 'v4'
            assert run('tcp', 0, six='auto', before=touch('unprotected'), during=unsafe)[0] == 'tcp'

        def steady(root):
            state = root / 'state'
            assert (state / 'mode6').read_text().strip() == 'dual'
            starts = (root / 'log').read_text().splitlines().count('xray')
            (state / 'recheck6').touch()
            os.kill(int((state / 'pid').read_text()), signal.SIGUSR1)
            for _ in range(50):
                if (root / 'log').read_text().count('firewall6 node true') >= 2:
                    break
                time.sleep(0.1)
            else:
                raise AssertionError('missed IPv6 recheck')
            time.sleep(0.4)
            assert (root / 'log').read_text().splitlines().count('xray') == starts
        assert run('udp', 1, six='auto', during=steady) == ('tcp-after-probe', [
            listen, render, guard, 'xray', 'xray six', 'control probe', render + ' tcp', 'xray', 'xray six',
            up, up6.format('auto'), 'control probe6', 'firewall6 node true', render + ' tcp',
            'xray', 'xray six', 'control probe6', 'firewall6 node true'])
        # A core that cannot have the listeners starts once more without them.
        assert run('tcp', 0, six='proxy', before=touch('dead6')) == ('tcp', [listen, render, guard, 'xray', render, 'xray', up, up6.format('proxy')])
        def check_block(root):
            state = root / 'state'
            assert not (state / 'lan6').exists() and (state / 'ipv6').read_text().strip() == 'block'
            assert (state / 'mode6').read_text().strip() == 'v4'
        assert run('tcp', 0, six='auto', before=touch('deadDual'), during=check_block)[0] == 'tcp'

        def lost_during_recheck(root):
            state = root / 'state'
            pid = (state / 'child.pid').read_text()
            for name in ('nolan', 'no6', 'recheck6'):
                (state / name).touch()
            parent = int((state / 'pid').read_text())
            os.kill(parent, signal.SIGUSR1)
            time.sleep(1)
            assert (state / 'recheck6').exists() and (state / 'child.pid').read_text() == pid
            (state / 'nolan').unlink()
            os.kill(parent, signal.SIGUSR1)
            for _ in range(100):
                time.sleep(0.1)
                if (state / 'child.pid').read_text() != pid and (state / 'status').read_text().strip() == 'running':
                    break
            assert (state / 'mode6').read_text().strip() == 'local' and not (state / 'recheck6').exists()
        assert run('tcp', 0, six='auto', during=lost_during_recheck)[0] == 'tcp'

        # If the rules could not be set, the background check does it, also on Lite.
        for full in (True, False):
            assert run('tcp', 0, six='block', full=full, before=touch('taken6'), wait=8)[1][-3:] == [up6.format('block'), listen, up6.format('block')], full

        def lost(root):
            (root / 'state/lost6').touch()
            time.sleep(7)
        assert run('tcp', 0, six='proxy', during=lost)[1][-2:] == [listen, up6.format('proxy')]

        # Lite with nft looks less often, but it does look wherever there are rules: with
        # listeners, without them, and after a core that could not have them.
        def lost_lite(root):
            (root / 'state/lost6').touch()
            time.sleep(14)
        for case, back in (({}, [listen]), ({'nosix': '1'}, []), ({'before': touch('dead6')}, [])):
            got = run('tcp', 0, six='block', full=False, during=lost_lite, **case)[1]
            assert got[-1 - len(back):] == [*back, up6.format('block')] and got.count(up6.format('block')) == 2 and got.count(listen) == 1 + len(back), (case, got)

        # Another LAN device in place of the first needs new listeners.
        def replaced(root):
            (root / 'state/number6').write_text('7')
            lost(root)
            time.sleep(9)
        got = run('tcp', 0, six='proxy', during=replaced)[1]
        assert got[-10:] == [render, 'firewall6 node false', 'firewall6 ranges', 'xray', 'xray six', 'control probe6', 'firewall6 node true'] + reload6 and got.count('xray') == 4, got
        # Without a LAN a new core could not start, so the old one stays until it is back.
        def outage(root):
            state, before = root / 'state', (root / 'log').read_text()
            (state / 'nolan').touch()
            (state / 'number6').write_text('7')
            lost(root)
            time.sleep(6)
            assert (root / 'log').read_text() == before and (state / 'status').read_text() == 'running\n'
            (state / 'again').touch()
            time.sleep(8)
            assert (root / 'log').read_text().split('\n').count('xray') == 2 and (state / 'status').read_text() == 'starting\n'
            (state / 'nolan').unlink()
            time.sleep(12)
            assert (state / 'status').read_text() == 'running\n'
        got = run('tcp', 0, six='proxy', during=outage)[1]
        assert got.count('xray') == 4 and got.count(listen) == 2 and got[-4:] == ['firewall6 node true'] + reload6, got
        # A node that failed the first test gets another one later.
        assert 'control follow6' in run('tcp', 0, six='auto', updates=True, wait=7)[1]

        # The next start of the core asks again. An old list that stays ends IPv6 for now.
        def next6(**files):
            def during(root):
                for name in files:
                    (root / 'state' / name).touch()
                start = len((root / 'log').read_text().splitlines())
                switch(dns='tcp')(root)
                calls.extend((root / 'log').read_text().splitlines()[start:])
            calls = []
            run('tcp', 0, six='proxy', during=during)
            return calls
        assert next6(no6=1) == [render, 'firewall6 node false', 'firewall6 ranges', 'xray', 'xray six', 'control probe6', 'firewall6 node false'] + reload6
        assert next6(stuck6=1) == [render, 'firewall6 node false', 'firewall6 ranges', 'firewall6 down', render, up6.format('proxy'), 'xray']
    # Switch state becomes visible only after the new child listens.
    def pending(root):
        state = root / 'state'
        (state / 'standby.pending').write_text('2')
        switch(dns='tcp')(root)
        assert (state / 'standby').read_text() == '2'
    assert run('tcp', 0, during=pending)[1][-1] == 'control switch-done'

    def failed_switch(root):
        state = root / 'state'
        for name in ('standby.pending', 'failed', 'again'):
            (state / name).touch()
        os.kill(int((state / 'pid').read_text()), signal.SIGUSR1)
    got, calls = run('tcp', 0, during=failed_switch, wait=8)
    assert got == 'core' and calls[-1] == 'control switch-failed', calls

    # A changed bridge and IPv4 address require new sockets and fresh guards.
    def moved(root):
        state = root / 'state'
        (state / 'move').touch()
        for _ in range(110):
            if (state / 'lan').is_file() and (state / 'lan').read_text().strip() == '127.0.0.2':
                assert (state / 'devices').read_text().strip() == 'br-guest'
                return
            time.sleep(0.1)
        raise AssertionError((root / 'log').read_text())
    assert run('tcp', 0, during=moved)[1][-1] == 'firewall up br-guest 127.0.0.2 true false'

    # An upstream or permanently missing network can never keep its old
    # interception rules. A brief netifd outage needs no restart.
    def temporary(root):
        missing = root / 'state/missing'
        missing.touch()
        time.sleep(2)
        missing.unlink()
        time.sleep(2)
    assert run('tcp', 0, custom=True, during=temporary)[1].count('xray') == 1
    for event, timeout in [('uplink', 4), ('missing', 11)]:
        def disconnected(root):
            (root / 'state' / event).touch()
        got, calls = run('tcp', 0, custom=True, during=disconnected, wait=timeout)
        assert got == 'lan' and calls[-1] == 'firewall down', (event, calls)

    # Brief child crashes keep the same rules. A persistent crash loop stops.
    def crash(root):
        state = root / 'state'
        for count in range(1, 5):
            os.kill(int((state / 'child.pid').read_text()), signal.SIGKILL)
            if count == 4:
                break
            for _ in range(90):
                if (root / 'log').read_text().splitlines().count('xray') > count and (state / 'status').read_text().strip() == 'running':
                    break
                time.sleep(0.1)
            else:
                raise AssertionError((root / 'log').read_text())
    got, calls = run('tcp', 0, during=crash, wait=3)
    assert got == 'core' and calls.count('xray') == 4 and calls.count(guard) == calls.count(up) == 1, calls

    # Rules cleared by a firewall restart come back while the same core keeps running.
    assert run('udp', 1, lose='once', wait=7) == ('tcp-after-probe', [render, guard, 'xray', 'control probe', render + ' tcp', 'xray', up, guard, up])
    assert run('tcp', 0, lose='once', wait=7) == ('tcp', [render, guard, 'xray', up, guard, up])
    # Lite with nft looks less often. It also needs the mainland ranges again, which the
    # rules have used up.
    def ranges(root):
        (root / 'state/cn.nft').write_text('ranges\n')

    def lost_ranges(root):
        (root / 'state/cn.nft').unlink()
        time.sleep(7)
        assert not (root / 'state/cn.nft').exists()
        time.sleep(7)
        assert (root / 'state/cn.nft').read_text() == 'ranges\n'
    assert run('tcp', 0, lose='once', full=False, before=ranges, during=lost_ranges) == ('tcp', [render, guard, 'xray', up, guard, up])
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
