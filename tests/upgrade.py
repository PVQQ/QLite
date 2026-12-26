"""Exercise the web upgrade transaction in a temporary router filesystem."""
from pathlib import Path
import hashlib
import subprocess
import tempfile
import tarfile

scripts = Path(__file__).resolve().parents[1] / 'scripts'


def exercise(running, failure='', method='web'):
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        base = root / 'usr/lib/q-lite'
        base.mkdir(parents=True)
        (base / '.owned').touch()
        (base / 'old').touch()
        (root / 'etc/q-lite').mkdir(parents=True)
        config = root / 'etc/q-lite/state.json'
        config.write_text('saved')
        status = root / 'var/run/q-lite/status'
        status.parent.mkdir(parents=True)
        status.write_text('running' if running else 'off')
        service = root / 'etc/init.d/q-lite'
        service.parent.mkdir()
        service.write_text(f"""#!/bin/sh
case "$1" in
 running) grep -q running {status};;
 stop) echo off >{status};;
 start)
    if [ '{failure}' = start ] && [ ! -e {base}/old ]; then exit 1; fi
    if [ '{failure}' = async ] && [ ! -e {base}/old ]; then echo core >{status}; exit 0; fi
    echo running >{status};;
esac
""")
        service.chmod(0o755)

        def local(script):
            for name in ['/etc/', '/var/run/', '/usr/', '/tmp/luci-']:
                script = script.replace(name, tmp + name)
            return script

        package = root / 'pkg'
        (package / 'ui').mkdir(parents=True)
        control = package / 'control'
        control.write_text('#!/bin/sh\necho 0.5.1\n')
        control.chmod(0o755)
        setup = local((scripts / 'install.sh').read_text())
        if method != 'web':
            # Exercise the lock delegation used only for manual upgrades.
            (package / 'installer-v2').touch()
            control.write_text('#!/bin/sh\n[ "$1" = install-lock ] || exit 55\nexec sh "$2" locked\n')
            if method == 'ssh':
                setup = local((scripts.parent / 'install.sh').read_text().split("<<'Q_LITE_SETUP'\n")[1].split('\nQ_LITE_SETUP\n')[0])
        setup = setup.replace('\nensure_rpcd\n', '\n' + ('false' if failure == 'rpc' else ':') + '\n')
        (root / 'install.sh').write_text(setup)
        files = ['install.sh', 'pkg/control']
        (root / 'manifest').write_text(''.join(hashlib.sha256((root / f).read_bytes()).hexdigest() + '  ' + f + '\n' for f in files))
        if failure == 'manifest':
            control.write_text('bad')
        archive = root / 'bundle.tgz'
        with tarfile.open(archive, 'w:gz') as tar:
            for name in ['pkg', 'manifest', 'install.sh']:
                tar.add(root / name, arcname=name)
        checks = """set -eu
platform=mipsel
tier=lite
fail() { exit 1; }
jsonfilter() { cat; }"""
        script = local((scripts / 'upgrade.sh').read_text()).replace('@CHECKS@', checks)
        command = ['sh', '-c', script, 'upgrade', 'install', 'mipsel', str(archive),
                   '0.5.2' if failure == 'version' else '0.5.1'] if method == 'web' else ['sh', 'install.sh']
        result = subprocess.run(command, cwd=root, timeout=10, capture_output=True)
        if running and failure in ('rpc', 'start', 'async'):
            assert b'Q RESTORED' in result.stdout, result
        assert (result.returncode == 0) == (not failure), result
        assert (base / 'old').exists() == bool(failure), result
        assert (base / 'control').exists() == (not failure)
        assert config.read_text() == 'saved'
        assert status.read_text().strip() == ('running' if running else 'off')
        assert not list(base.parent.glob('.q-lite.*'))


for active in (True, False):
    for error in ('', 'rpc', 'manifest', 'version'):
        exercise(active, error)
exercise(True, 'start')
exercise(True, 'async')

for method in ('ssh', 'offline'):
    for active in (True, False):
        for error in ('', 'rpc'):
            exercise(active, error, method)
    exercise(True, 'start', method)
    exercise(True, 'async', method)
