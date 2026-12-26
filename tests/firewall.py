"""Check the rules the firewall script emits, using stub nft, iptables and ip commands."""
from pathlib import Path
import os
import re
import shutil
import subprocess
import tempfile

script = (Path(__file__).resolve().parents[1] / 'root/usr/lib/q-lite/firewall').read_text()
shell = shutil.which('sh')
# Leave out the host's own firewall tools, so one that has no stub is really missing.
others = [p for p in os.environ['PATH'].split(os.pathsep) if not any(os.path.exists(f'{p}/{t}') for t in ('nft', 'iptables'))]
stub = r"""#!/bin/sh
name=${0##*/}
input=''
if [ "$*" = "-c -f -" ]; then cat >/dev/null; [ "$FAIL" != check ]; exit; fi
if [ "$name" = nft ] && [ "$1" = -f ]; then
    if [ "$2" = - ]; then input=$(cat); else input=$(cat "$2"); fi
fi
line="$name $* $input"
word=$(printf %s "$FAIL" | tr "#" " ")
if [ -n "$word" ]; then case "$line" in *"$word"*) exit "${FAILCODE:-1}";; esac; fi
# Remember which chains (N), hooks (H) and table exist.
case "$line" in
    iptables*)
        [ -z "$BUSY" ] || exit 4
        eval "last=\${$#}"
        case "$5 $6" in
            '-S '*) [ -e "$LOG.N$6" ]; exit;;
            '-C '*) [ -e "$LOG.N$last" ] || exit 2; [ -e "$LOG.H$last" ]; exit;;
            '-N '*) [ ! -e "$LOG.N$6" ] || exit 1; : >"$LOG.N$6";;
            '-X '*) [ -e "$LOG.N$6" ] && [ ! -e "$LOG.H$6" ] || exit 1; rm -f "$LOG.N$6";;
            '-D '*) [ -e "$LOG.H$last" ] || exit 1; rm -f "$LOG.H$last";;
            -[IA]\ PREROUTING|-I\ INPUT|-I\ FORWARD) : >"$LOG.H$last";;
        esac;;
    'nft -t list tables'*) [ ! -e "$LOG.table" ] || echo 'table ip q_lite'; exit;;
    'nft list table ip q_lite'*) [ -e "$LOG.table" ]; exit;;
    'nft -f - table ip q_lite {'*) : >"$LOG.table";;
    'nft delete table'*) [ -z "$STUCK" ] && [ -e "$LOG.table" ] || exit 1; rm -f "$LOG.table";;
    'nft list'*) exit 1;;
    'ip -4 -o addr show'*) echo '2: wan inet 203.0.113.9/24 scope global wan'; exit;;
    'ip -4 rule show'*) [ ! -e "$LOG.rule" ] || echo '109: from all fwmark 0x40000000/0x40000000 lookup 19534'; exit 0;;
    'ip -4 route show table 19534'*) [ ! -e "$LOG.route" ] || echo 'local default dev lo scope host'; exit 0;;
    'ip -4 rule add'*) : >"$LOG.rule";;
    'ip -4 rule del'*) rm -f "$LOG.rule";;
    'ip -4 route add'*) : >"$LOG.route";;
    'ip -4 route del'*) rm -f "$LOG.route";;
    'ip '*' show'*) exit;;
esac
printf '%s\n' "$line" >>"$LOG"
"""


def run(cn=True, quic='false', udp='true', fail='', marker=None, tools=('nft', 'iptables', 'ip'), code=0, bridge=None, during=None, dev='br-lan', devices='', clients=''):
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        state = root / 'state'
        state.mkdir()
        if devices or clients:
            (state / 'devices').write_text(devices or dev)
            (state / 'clients').write_text(clients)
            if ' ' in devices:
                (state / 'multi').touch()
            shutil.copy(Path(__file__).resolve().parents[1] / 'root/usr/lib/q-lite/policy', root)
        if cn:
            (state / 'cn.nft').write_text('add element ip q_lite cn { 1.0.1.0-1.0.3.255 }\n')
        for name in tools:
            (root / name).write_text(stub)
            (root / name).chmod(0o755)
        path = root / 'firewall'
        if bridge:
            (root / 'net/br-lan/bridge').mkdir(parents=True)
            # The global switch, then the one of this bridge.
            (root / 'call').write_text(bridge[0])
            (root / 'net/br-lan/bridge/nf_call_iptables').write_text(bridge[1])
        path.write_text(script.replace('/var/run/q-lite', str(state)).replace('/sys/class/net', str(root / 'net'))
                        .replace('/proc/sys/net/bridge/bridge-nf-call-iptables', str(root / 'call')))
        env = dict(os.environ, PATH=os.pathsep.join([tmp, *others]), LOG=str(root / 'log'), FAIL=fail)
        for step in ('guard', 'up'):
            got = subprocess.run([shell, str(path), step, dev, '192.168.8.1', udp, quic], env=env, timeout=20).returncode
            assert got == (code if step == 'up' else 0), (step, got)
            assert not (state / 'cn.nft').exists()
        rules = (root / 'log').read_text()
        if marker is not None:
            assert (state / 'cn').read_text().split() == marker, (fail, marker)
        if during:
            during(root, lambda step, **more: subprocess.run([shell, str(path), step], env=dict(env, **more), timeout=20).returncode)
        start = (root / 'log').stat().st_size
        subprocess.run([shell, str(path), 'down'], env=env, check=True, timeout=20)
        undone = (root / 'log').read_text()[start:]
        for line in rules.splitlines():
            if re.match(r'ip -4 (rule|route) add', line):
                assert line.replace(' add ', ' del ') in undone, line
        assert not list(root.glob('log.*')), 'rules left after down'
        for name in ('devices', 'clients', 'multi'):
            (state / name).unlink(missing_ok=True)
        assert not list(state.iterdir()), 'state left after down'
        return rules


def ordered(rules, *parts):
    places = [rules.index(p) for p in parts]
    assert places == sorted(places), parts


direct = 'ip daddr @cn fib daddr . mark oif exists fib daddr . mark oifname != "br-lan"'
skip = '--mark 0x20000000/0x20000000 -j RETURN'
tproxy = '-j TPROXY --on-ip'
rules = run(marker=['udp', 'tcp'])
# DNS is taken over before mainland addresses leave the proxy path.
ordered(rules, 'tcp dport 53 redirect', f'prerouting {direct} return', 'tcp redirect to :19531')
ordered(rules, f'udp {direct} meta mark set meta mark | 0x20000000', skip, tproxy)
# The skip mark must be gone before routing, or it would defeat exact fwmark rules.
# iptables' mangle chain has priority -150, so set the mark before it and clear it after.
lan = 'iifname "br-lan" meta l4proto udp'
ordered(rules, 'cn_udp { type filter hook prerouting priority -151;', f'cn_udp {lan} meta mark set meta mark & 0xdfffffff', f'cn_udp {lan} {direct}',
        'cn_unmark { type filter hook prerouting priority -149;', f'cn_unmark {lan} meta mark & 0x20000000 == 0x20000000 meta mark set meta mark & 0xdfffffff')
assert 'dport 443 reject with icmp type port-unreachable' in rules and 'dport 443 drop' not in rules

# Older kernels cannot reject in prerouting.
assert 'dport 443 drop' in run(fail='reject')
assert 'dport 443' not in run(quic='true')

# With "direct", QUIC that the kernel forwards to mainland addresses passes. All other QUIC is refused.
for udp, rest in (('true', ['udp', 'tcp']), ('false', ['tcp'])):
    ordered(rules := run(quic='direct', udp=udp, marker=['quic', *rest]), 'quic { type filter hook prerouting priority -155;', '192.168.0.0/16 } return',
            f'q_lite quic {direct} return', 'dport 443 reject')
    assert rules.count('add chain ip q_lite quic') == 1
# Without the set, or if the exception is refused, all QUIC is.
assert '@cn' not in run(quic='direct', cn=False)
ordered(rules := run(quic='direct', fail='quic#ip#daddr#@cn', marker=['udp', 'tcp']), 'q_lite quic', 'dport 443 reject')
assert 'q_lite quic ip daddr @cn' not in rules
# A forward chain sees the exit that was chosen, and Linux 5.4 has no fib lookup there.
rules = run(quic='direct', fail='prerouting#priority#-155;', marker=['quic', 'udp', 'tcp'])
ordered(rules, 'quic { type filter hook forward priority -155;', 'q_lite quic ip daddr @cn oifname != "br-lan" return', 'dport 443 reject')
ordered(rules, 'Q_LITE_UDP -p udp --dport 443 -j RETURN', tproxy)
ordered(rules := run(quic='direct', fail='reject'), f'q_lite quic {direct} return', 'dport 443 drop')

# Xray handles everything when there is no set.
for options in ({'cn': False}, {'fail': '1.0.1.0'}):
    rules = run(**options)
    assert '@cn' not in rules and skip not in rules and tproxy in rules and 'tcp redirect to :19531' in rules, options
# Each part of the bypass is optional. A failure leaves the other part and the proxy itself working.
rules = run(fail='cn_udp', marker=['tcp'])
assert skip not in rules and tproxy in rules and f'{direct} return' in rules
rules = run(fail='--mark', marker=['tcp'])
assert skip not in rules and tproxy in rules and 'delete chain ip q_lite cn_udp' in rules and 'delete chain ip q_lite cn_unmark' in rules
rules = run(fail='prerouting#ip#daddr#@cn', marker=['udp'])
assert skip in rules and '@cn return' not in rules and 'tcp redirect to :19531' in rules
rules = run(fail='oifname', marker=[])
assert '@cn' not in rules and skip not in rules and tproxy in rules and 'tcp redirect to :19531' in rules
assert tproxy not in run(udp='false', marker=['tcp'])

# Linux 5.4 refuses QUIC when forwarding, so it must pass the proxy by.
rules = run(fail='prerouting#priority#-155;')
assert 'quic { type filter hook forward priority -155;' in rules and 'dport 443 reject' in rules
ordered(rules, 'Q_LITE_UDP -p udp --dport 443 -j RETURN', tproxy)
assert 'Q_LITE_UDP -p udp --dport 443' not in run()

# No TPROXY for iptables: the same UDP rules in nft, without the skip mark.
for options in ({'fail': 'j#TPROXY'}, {'tools': ('nft', 'ip')}):
    rules = run(marker=['udp', 'tcp'], **options)
    ordered(rules, 'clients { type filter hook prerouting priority -150;', 'q_lite clients udp dport { 53, 67, 68 } return', '240.0.0.0/4 } return',
            f'q_lite clients {direct} return', 'tproxy to 192.168.8.1:19534 meta mark set meta mark | 0x40000000 accept', 'q_lite clients drop')
    ordered(rules, 'q_lite clients iifname != "br-lan" return', 'q_lite clients meta l4proto != udp return', 'q_lite clients udp dport')
    assert '0x20000000' not in rules and 'lookup 19534' in rules
run(tools=('nft', 'ip'), fail='tproxy#to', code=43)
# The ip command of BusyBox refuses the number of the table.
for tools in (('nft', 'ip'), ('nft', 'iptables', 'ip'), ('iptables', 'ip')):
    run(tools=tools, fail='route#add', code=43)
    run(tools=tools, fail='route#add', udp='false')
assert 'tcp redirect to :19531' in run(tools=('nft', 'ip'), fail='tproxy#to', udp='false')

# OpenWrt 21.02 has no nft. Xray then handles mainland traffic too.
old = ('iptables', 'ip')
rules = run(tools=old)
assert '\nnft ' not in rules and '@cn' not in rules
ordered(rules, '-t filter -N Q_LITE_IN', 'Q_LITE_IN -i br-lan -d 192.168.8.1 -p tcp --dport 19531 -m conntrack --ctstate DNAT -j RETURN',
        'Q_LITE_IN -d 192.168.8.1 -p udp --dport 19534 -j DROP', '-t filter -I INPUT 1 -j Q_LITE_IN')
ordered(rules, 'Q_LITE_NAT -p udp --dport 53 -j REDIRECT', '--dst-type LOCAL -j RETURN', 'Q_LITE_NAT -d 192.168.0.0/16 -j RETURN',
        '-p tcp -j REDIRECT --to-ports 19531', 'nat -I PREROUTING 1 -i br-lan -j Q_LITE_NAT')
ordered(rules, 'Q_LITE_UDP -p udp --dport 443 -j RETURN', tproxy)
assert 'REJECT --reject-with icmp-port-unreachable' in rules and 'Q_LITE_QUIC -j DROP' in run(tools=old, fail='REJECT')
assert '443' not in run(tools=old, quic='true') and run(tools=old, quic='direct') == run(tools=old)
run(tools=old, fail='TPROXY', code=43)
assert tproxy not in run(tools=old, udp='false', fail='TPROXY')
ordered(rules := run(tools=old), 'filter -I FORWARD 1 -i br-lan -p udp --dport 443 -j Q_LITE_QUIC')
rules = run(tools=old, fail='addrtype')
ordered(rules, 'Q_LITE_NAT -d 203.0.113.9 -j RETURN', 'REDIRECT --to-ports 19531')
# An nft command without kernel support counts as no nft.
assert 'Q_LITE_IN' in run(fail='check') and 'Q_LITE_IN' not in run()

# nft TPROXY must let blocked QUIC through to the forward rule as well.
script_54 = script.replace("block 'prerouting priority -155' \"$refuse\"", 'false')
assert script_54 != script
script, saved = script_54, script
assert 'udp dport { 53, 67, 68, 443 } return' in run(tools=('nft', 'ip')) and '443 }' not in run(tools=('nft', 'ip'), quic='true')
script = saved

# Bridge filtering breaks TPROXY. TCP alone is unaffected.
for dev in ('br-lan', 'br-lan.1'):
    for switches in ('10', '01'):
        run(bridge=switches, code=44, dev=dev)
    assert tproxy in run(bridge='00', dev=dev) and 'tcp redirect' in run(bridge='11', udp='false', dev=dev)


# The service asks regularly whether the rules are still there.
def lost(*names):
    def during(root, step):
        assert step('check') == 0
        for name in names:
            (root / f'log.{name}').unlink()
        assert step('check') == 1, names
    return during


def busy(root, step):
    # Another program holds the lock. That says nothing about the rules, and what
    # could not be removed must stay on record for the next attempt.
    assert step('check', BUSY='1') == 0
    before = {p.name for p in (root / 'state').iterdir()}
    assert step('down', BUSY='1', STUCK='1') == 1
    assert before == {p.name for p in (root / 'state').iterdir()} and step('check') == 0


def bridge_later(root, step):
    assert step('check') == 0
    (root / 'call').write_text('1')
    assert step('check') == 1


nft_only = ('nft', 'ip')
for tools in (('nft', 'iptables', 'ip'), old, nft_only):
    run(tools=tools, during=lost('rule'))
    run(tools=tools, during=lost('route'))
    run(tools=tools, during=bridge_later, bridge='00')
for tools in (('nft', 'iptables', 'ip'), old):
    run(tools=tools, during=busy)
    # The hook alone, or the chain with it, as after a flush of the table.
    for names in (('HQ_LITE_UDP',), ('HQ_LITE_UDP', 'NQ_LITE_UDP')):
        run(tools=tools, during=lost(*names))
for name in ('NAT', 'IN'):
    for names in ((f'HQ_LITE_{name}',), (f'HQ_LITE_{name}', f'NQ_LITE_{name}')):
        run(tools=old, during=lost(*names))
for tools in (('nft', 'iptables', 'ip'), nft_only):
    run(tools=tools, during=lost('table'))
# iptables is there but has no TPROXY, so its missing chain is no reason to act.
run(fail='j#TPROXY', during=lost('table'))


# A trial chain that an earlier start left behind must not hide TPROXY.
script = saved.replace('    try() {', '    ipt -N Q_LITE_TRY\n    try() {')
assert script != saved and tproxy in run() and tproxy in run(tools=old)
script = saved

# iptables' own exit codes, such as 4 for a busy lock, must not pass for ours.
for own in ('3', '4'):
    os.environ['FAILCODE'] = own
    for tools in (('nft', 'iptables', 'ip'), old):
        run(tools=tools, fail='-N#Q_LITE_UDP', code=int(own))
del os.environ['FAILCODE']


def no_table(root, step):
    # A missing table holds no chain, so nothing remains to be removed.
    for name in root.glob('log.*'):
        name.unlink()
    assert step('down', FAIL='-S#Q_LITE', FAILCODE='3') == 0 and not list((root / 'state').iterdir())


run(tools=old, udp='false', during=no_table)

# Explicit client policy works ahead of the mainland bypass on every path.
policy = 'ether 02:00:00:00:00:11 direct\nip 192.168.1.1/32 default\nip 192.168.1.0/24 global\nip6 2001:db8::/64 direct\n'
rules = run(devices='br-lan br-guest.10', clients=policy)
assert 'ip6 saddr' not in rules and 'iptables' not in rules
assert 'iifname != { "br-lan", "br-guest.10" } return' in rules
for chain in ('quic', 'clients', 'prerouting'):
    ordered(rules, f'{chain} ether saddr 02:00:00:00:00:11 return', f'{chain} ip saddr 192.168.1.1/32 goto {chain}_default',
            f'{chain} ip saddr 192.168.1.0/24 goto {chain}_global', f'{chain} goto {chain}_default')
assert 'prerouting_global meta l4proto tcp dnat to 192.168.8.1:19536' in rules
assert 'clients_global meta l4proto udp tproxy to 192.168.8.1:19537' in rules
assert 'tcp dport { 19531,19532,19536 } drop' in rules and 'udp dport { 19532,19534,19537 } drop' in rules
assert 'prerouting_default ip daddr @cn' in rules and 'prerouting_global ip daddr @cn' not in rules
assert 'redirect to :19531' in run(clients='ip 192.168.1.0/24 direct\n')
run(devices='br-lan br-guest', fail='tproxy#to', code=43)

# Exercise v6 fallbacks without requiring host IPv6 or touching any host rules.
stub6 = r"""#!/bin/sh
printf '%s %s\n' "${0##*/}" "$*" >>"$LOG"
case "${0##*/}" in
    ip6tables)
        if [ "$4" = mangle ]; then [ -z "$BUSY" ] || exit 4; exit 0; fi
        shift 4
        chain=$2
        case "$1" in
            -S) test -e "$LOG.$chain"; exit;;
            -N) [ -z "$BUSY" ] || exit 4; : >"$LOG.$chain";;
            -X) rm -f "$LOG.$chain";;
            -C|-D|-I)
                op=$1; shift 2; [ "$op" != -I ] || shift
                test "$1" = -i || exit 2
                file="$LOG.$chain-$2"
                case "$op" in
                    -C) test -e "$file"; exit;;
                    -D) rm -f "$file";;
                    -I) test "$FAIL" != "$chain-$2" || exit 1; : >"$file";;
                esac;;
        esac;;
    nft)
        case "$*" in
            '-f -') rules=$(cat)
                case "$rules" in
                    *'chain input {'*) : >"$LOG.input";;
                    *'chain ip6 q_lite forward {'*) : >"$LOG.forward";;
                esac;;
            '-c -f -') cat >/dev/null;;
            'list table ip6 q_lite') test -e "$LOG.input" || test -e "$LOG.forward"; exit;;
            'list chain ip6 q_lite '*)
                [ -e "$LOG.$5" ] || exit 1
                echo "ip6 daddr fd51:4c69:7465::1 drop";;
            'delete table ip6 q_lite') rm -f "$LOG.input" "$LOG.forward";;
        esac;;
    ip)
        case "$*" in
            '-6 addr add '*) [ ! -s "$PROC" ] || exit 2; echo 'fd514c69746500000000000000000001 01' >"$PROC";;
            '-6 addr del '*) [ -z "$STUCK" ] || exit 1; : >"$PROC";;
        esac;;
esac
"""

with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)
    state = root / 'state'
    state.mkdir()
    proc = root / 'if_inet6'
    log = root / 'log'
    (root / 'net/br-lan').mkdir(parents=True)
    (root / 'net/br-lan/ifindex').write_text('2\n')
    lib = Path(__file__).resolve().parents[1] / 'root/usr/lib/q-lite'
    path = root / 'firewall6'
    path.write_text((lib / 'firewall6').read_text().replace('/var/run/q-lite', str(state))
                    .replace('/sys/class/net', str(root / 'net')).replace('/proc/net/if_inet6', str(proc)))
    shutil.copy(lib / 'policy', root)
    for tool in ('cat', 'grep', 'rm', 'wc', 'awk'):
        (root / tool).symlink_to(shutil.which(tool))

    def provide(name):
        (root / name).write_text(stub6)
        (root / name).chmod(0o755)

    def six(action, expected=0, **more):
        env = dict(PATH=tmp, LOG=str(log), PROC=str(proc), **more)
        result = subprocess.run([shell, path, *action.split()], env=env, timeout=10)
        assert result.returncode == expected, (action, more, result.returncode)

    def status():
        return (state / 'ipv6').read_text().strip()

    up6 = 'up br-lan auto false false'
    provide('ip')
    six(up6)
    assert status() == 'off'
    six('check')
    proc.touch()
    six('check', 1)
    six('down')
    six(up6)
    assert status() == 'unprotected'
    six('check', 1)
    six('down')

    # With two LANs, a partial hook failure must not claim protection or
    # leave a half-installed chain. Recovery covers both interfaces.
    provide('ip6tables')
    (state / 'devices').write_text('br-lan br-guest\n')
    (state / 'multi').touch()
    six(up6, FAIL='INPUT-br-guest')
    assert status() == 'unprotected' and not list(root.glob('log.*'))
    six('down')
    six(up6)
    assert status() == 'block'
    six('check')
    assert all((root / f'log.{chain}-{dev}').exists()
               for chain in ('INPUT', 'FORWARD') for dev in ('br-lan', 'br-guest'))
    (root / 'log.FORWARD-br-guest').unlink()
    six('check', 1)
    six('down')
    assert not list(root.glob('log.*'))
    (state / 'multi').unlink()
    (state / 'devices').unlink()

    # Bounded lock retries and a later successful start.
    for i in range(6):
        six(up6, 4 if i < 5 else 0, BUSY='1')
    assert status() == 'unprotected'
    six('down')
    six(up6)
    assert status() == 'block' and not (state / 'busy6').exists()
    six('down')

    # A lost guard, even if the table survives, is a failed health check.
    provide('nft')
    six('listen br-lan')
    six(up6)
    assert status() == 'node'
    six('node true')
    assert status() == 'tcp'
    six('check')
    six('down', 1, STUCK='1')
    assert proc.stat().st_size and (root / 'log.input').exists()
    (root / 'log.input').unlink()
    six('check', 1)
    (state / 'udp6').write_text('br-lan\n')
    six('down', 1, BUSY='1')
    assert not proc.stat().st_size and not (state / 'lan6').exists() and (state / 'udp6').exists()
    six('down')
    assert not proc.stat().st_size and not list(root.glob('log.*'))
    ordered(log.read_text(), 'ip -6 addr del', 'nft delete table ip6 q_lite')
    six('listen br-lan')
    (root / 'log.input').unlink()
    six(up6)
    assert status() == 'block' and not proc.stat().st_size and not (state / 'lan6').exists()
    six('down')

    # Never claim an address we did not install or remove it on rollback.
    proc.write_text('fd514c69746500000000000000000001 01\n')
    six('listen br-lan', 1)
    assert proc.stat().st_size and not list(root.glob('log.*'))
