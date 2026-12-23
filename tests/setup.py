"""Exercise rpcd startup and failure reporting without calling host init scripts."""
from pathlib import Path
import subprocess
import tempfile

src = Path(__file__).resolve().parents[1] / 'scripts/install.sh'
helpers = src.read_text().split('rollback() {', 1)[0]
assert 'ensure_rpcd() {' in helpers
helpers = helpers.replace('/etc/init.d/rpcd ', 'rpcd ')
stubs = r"""
pidof() { [ "$mode" != stopped ]; }
rpcd() {
    echo "$1" >>events
    [ "$1" != running ] && [ "$mode" != broken ]
}
sleep() { echo "$1" >>waits; }
jsonfilter() {
    [ "$*" = '-e @.version' ] || exit 1
    grep -q '"version"' && echo 0.1.1
}
ubus() {
    case "$*" in
        'list q-lite')
            echo poll >>polls
            [ "$mode" != missing ] || return 4
            if [ "$mode" = slow ] && [ "$(wc -l <polls)" -lt 10 ]; then return 4; fi
            echo q-lite ;;
        '-t 15 call q-lite state')
            echo call >>calls
            if [ "$mode" = slow ] && [ "$(wc -l <calls)" -lt 2 ]; then return 4; fi
            if [ "$mode" = error ]; then echo '{"error":"service"}'
            else echo '{"version":"0.1.1","active":"PRIVATE"}'; fi ;;
        *) exit 42 ;;
    esac
}
mode=$1
refresh=$2
trap 'echo "$phase"' EXIT
ensure_rpcd
phase=ready
"""


def case(mode, phase='ready', refresh=1):
    with tempfile.TemporaryDirectory() as tmp:
        proc = subprocess.run(['sh', '-c', helpers + stubs, 'test', mode, str(refresh)],
                              cwd=tmp, capture_output=True, text=True, timeout=8)
        assert (proc.returncode == 0) == (phase == 'ready'), (mode, proc)
        assert proc.stdout.splitlines()[-1] == phase, (mode, proc)
        assert 'PRIVATE' not in proc.stdout + proc.stderr
        return {p.name: p.read_text().splitlines() for p in Path(tmp).iterdir()}


assert case('unchanged', refresh=0) == {'calls': ['call']}
assert case('stopped')['events'] == ['running', 'start']
slow = case('slow')
assert slow['events'] == ['reload'] and len(slow['polls']) == 10 and len(slow['calls']) == 2
assert len(case('missing', 'rpcd-register')['waits']) == 30
assert len(case('error', 'rpcd-state')['calls']) == 2
assert len(case('error', 'rpcd-state', refresh=0)['calls']) == 3
assert case('broken', 'rpcd-reload')['events'] == ['reload']
