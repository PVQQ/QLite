"""Verify the target selected by the offline installer without opening a connection."""
import hashlib
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import zipfile

root = Path(__file__).resolve().parents[1]
with tempfile.TemporaryDirectory() as tmp:
    d = Path(tmp)
    archive = d / 'installer.pyz'
    ssh = d / 'ssh'
    ssh.write_text("""#!/bin/sh
printf '%s\\n' "$@" > "$TARGET_LOG"
echo "Q READY mips_24kc 86016 57344"
""")
    ssh.chmod(0o755)
    log = d / 'target'
    env = dict(os.environ, PATH=str(d) + os.pathsep + os.environ['PATH'], TARGET_LOG=str(log))

    def run(*args):
        return subprocess.run([sys.executable, str(archive), *args], env=env,
                              capture_output=True, timeout=10).returncode

    for platform in ('mips', 'mipsel', 'arm32', 'arm64'):
        with zipfile.ZipFile(archive, 'w') as z:
            z.write(root / 'scripts/offline.py', '__main__.py')
            z.write(root / 'scripts/preflight.sh', 'preflight.sh')
            z.writestr('platform', platform)
            z.writestr('payload.tgz', b'fixture')
            z.writestr('digest', hashlib.sha256(b'fixture').hexdigest())
        for args in [(), ('--check',), ('--uninstall',), ('wrong',), ('127.0.0.1',)]:
            assert run(*args) != 0 and not log.exists()
        for addr in ['10.23.8.7', '172.18.1.254', '192.168.12.5']:
            assert run(addr, '--check', '--port', '2222') == 0
            arguments = log.read_text().splitlines()
            assert (root / 'scripts/preflight.sh').read_text() in log.read_text()
            assert f'[ "$platform" = {platform} ] || fail package' in log.read_text()
            assert 'root@' + addr in arguments and arguments[arguments.index('-p') + 1] == '2222'
            log.unlink()

