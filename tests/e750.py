"""Compare the firewall of the GL-E750 with the one in v0.1.3.

Work on other routers must not change what the E750 does. e750-v0.1.3.sh is the
script from that release. Replace it only when the E750 rules change on purpose.

This covers the firewall script only. The service script and the control program
decide which options it gets, and tests/service.py and the Go tests cover those.
"""
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile

HERE = Path(__file__).resolve().parent
# The E750 has nft, and iptables with TPROXY. Everything works at the first try.
# A typo in one of these trials would move a real E750 to other rules, so they are
# compared word for word.
TRIAL = '''table ip q_lite_try {
 set s { type ipv4_addr; flags interval; }
 chain a { type nat hook prerouting priority -105; fib daddr type local return; tcp dport 53 redirect to :19532; }
 chain b { type filter hook input priority -10; ct status dnat accept; }
}
'''
MARK = '0x40000000/0x40000000'
TPROXY = f'iptables -w 3 -t mangle -A Q_LITE_TRY -p udp -j TPROXY --on-port 19534 --tproxy-mark {MARK}'
STUB = r'''#!/bin/sh
name=${0##*/}
case "$name $*" in
    'ip -4 rule show'|'ip -4 route show table 19534') exit;;
    'nft -c -f -') cat >>"$LOG/trial"; exit;;
    'nft -f -') cat >>"$LOG/nft"; exit;;
    'nft -f '*) cat "$2" >>"$LOG/nft"; exit;;
    'nft delete table ip q_lite') rm "$LOG/nft"; exit;;
    'nft list table ip q_lite') [ -e "$LOG/nft" ]; exit;;
    'iptables -w 3 -t '*' -S '*) [ -e "$LOG/chain-$6" ]; exit;;
    'iptables -w 3 -t '*' -N '*) : >"$LOG/chain-$6";;
    'iptables -w 3 -t '*' -X '*) rm "$LOG/chain-$6";;
    'iptables -w 3 -t '*|'ip -4 rule add '*|'ip -4 rule del '*|'ip -4 route add '*|'ip -4 route del '*) ;;
    *) echo "$name $*" >>"$LOG/unexpected"; exit 99;;
esac
echo "$name $*" >>"$LOG/commands"
'''


def rules(log):
    """Reduce the recorded commands to the rules that are left, in order."""
    # A rule of the firmware shows whether ours come before or after it.
    chains, routes = {('mangle', 'PREROUTING'): ['firmware']}, []
    path = log / 'nft'
    for line in path.read_text().splitlines() if path.exists() else []:
        line = ' '.join(line.split())
        # Chains are independent of each other, so only the order within one counts.
        added = re.match(r'add (?:rule|chain|set|element) ip q_lite (\w+)', line)
        chains.setdefault('nft ' + (added[1] if added else 'table'), []).append(line)
    path = log / 'commands'
    for line in path.read_text().splitlines() if path.exists() else []:
        words = line.split()
        if words[0] == 'ip':
            verb, rest = words[3], words[2:3] + words[4:]
            if verb == 'add':
                routes.append(rest)
            elif rest in routes:
                routes.remove(rest)
            continue
        table, verb, chain, rest = words[4], words[5], (words[4], words[6]), words[7:]
        if verb == '-N':
            assert chain not in chains, line
            chains[chain] = []
        elif verb == '-A':
            chains.setdefault(chain, []).append(rest)
        elif verb == '-I':
            chains.setdefault(chain, []).insert(int(rest[0]) - 1, rest[1:])
        elif verb == '-D':
            if rest in chains.get(chain, []):
                chains[chain].remove(rest)
        elif verb == '-F':
            if chain in chains:
                chains[chain] = []
        elif verb == '-X':
            chains.pop(chain, None)
        else:
            raise AssertionError(line)
    return {k: v for k, v in chains.items() if v or k[1].startswith('Q_LITE')}, routes


def run(shell, script, ranges, udp, quic):
    with tempfile.TemporaryDirectory() as folder:
        root = Path(folder)
        for name in ('bin', 'log', 'state'):
            (root / name).mkdir()
        for name in ('nft', 'iptables', 'ip'):
            (root / 'bin' / name).write_text(STUB)
            (root / 'bin' / name).chmod(0o755)
        if ranges:
            (root / 'state/cn.nft').write_text('add set ip q_lite cn { type ipv4_addr; flags interval; }\n'
                                               'add element ip q_lite cn { 1.0.1.0/24, 223.5.5.0/24 }\n')
        # BusyBox ash can prefer its built-in ip applet over PATH.
        # Route both firewall versions through the same recording stub.
        text = 'ip() { "$LOG/../bin/ip" "$@"; }\n' + script.read_text(encoding='utf8')
        assert '/var/run/q-lite' in text
        (root / 'firewall').write_text(text.replace('/var/run/q-lite', str(root / 'state')), encoding='utf8')
        env = dict(os.environ, PATH=f"{root / 'bin'}:{os.environ['PATH']}", LOG=str(root / 'log'))

        def step(*args):
            subprocess.run([*shell, str(root / 'firewall'), *args], env=env, check=True, timeout=30)
            return rules(root / 'log'), {f.name: f.read_text() for f in (root / 'state').iterdir()}
        steps = [step('guard', 'br-lan', '192.168.8.1', udp, quic), step('up', 'br-lan', '192.168.8.1', udp, quic), step('down')]
        assert not (root / 'log/unexpected').exists(), (root / 'log/unexpected').read_text()
        trial, commands = root / 'log/trial', root / 'log/commands'
        return steps, trial.read_text() if trial.exists() else '', commands.read_text() if commands.exists() else ''


def main():
    shells = [['sh']] + ([['busybox', 'ash']] if shutil.which('busybox') else [])
    for shell in shells:
        for ranges in (True, False):
            for udp in ('true', 'false'):
                for quic in ('true', 'false'):
                    case = (shell, 'ranges' if ranges else 'no ranges', 'udp ' + udp, 'quic ' + quic)
                    released, _, _ = run(shell, HERE / 'e750-v0.1.3.sh', ranges, udp, quic)
                    current, trial, commands = run(shell, HERE.parent / 'root/usr/lib/q-lite/firewall', ranges, udp, quic)
                    for name, old, new in zip(('guard', 'up', 'down'), released, current):
                        assert old == new, (case, name, 'v0.1.3', old, 'now', new)
                    assert trial == TRIAL, (case, trial)
                    tried = [line for line in commands.splitlines() if '-A Q_LITE_TRY' in line]
                    assert tried == ([TPROXY] if udp == 'true' else []), (case, tried)
                    (chains, routes), files = current[1]
                    # The comparison means nothing if both sides recorded nothing.
                    assert 'nft table' in chains and (('mangle', 'Q_LITE_UDP') in chains) == (udp == 'true') == bool(routes)
                    assert current[2] == (({('mangle', 'PREROUTING'): ['firmware']}, []), {}), (case, 'left after down', current[2])


if __name__ == '__main__':
    main()
