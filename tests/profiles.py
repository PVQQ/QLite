"""Build a fixture without network access and exercise both installer paths."""
from pathlib import Path
from unittest.mock import patch
import io
import json
import subprocess
import sys
import tarfile
import tempfile

root = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(root))
from scripts import build, core


def fake_core(pkg, archive, platform):
    (pkg / 'xray').write_bytes(b'core')


def fake_go(command, **kwargs):
    Path(command[command.index('-o') + 1]).write_bytes(b'control')


assert set(core.PLATFORMS) == set(build.VERSIONS) == {'arm32', 'arm64', 'mips', 'mipsel'}
assert core.PLATFORMS['mipsel'][0] == {'GOARCH': 'mipsle', 'GOMIPS': 'softfloat'}
assert core.PLATFORMS['arm32'][0] == {'GOARCH': 'arm', 'GOARM': '7'}
# Stand in for the compilers, leaving the layout, metadata and manifests real.
with tempfile.TemporaryDirectory() as tmp:
    with patch.object(core, 'build_core', fake_core), patch.object(subprocess, 'check_output', return_value=str(root)), patch.object(subprocess, 'run', fake_go):
        blob = build.prepare(Path(tmp), None, 'arm32')

with tarfile.open(fileobj=io.BytesIO(blob)) as archive:
    setup = archive.extractfile('install.sh').read().decode()
    probe = (root / 'scripts/preflight.sh').read_text().rstrip()
    expected = (root / 'scripts/upgrade.sh').read_text().replace('@CHECKS@', probe)
    assert archive.extractfile('pkg/upgrade.sh').read().decode() == expected
    # Only exercise staging, never system registration.
    setup, marker, _ = setup.partition('if [ -e "$base" ]')
    assert marker
router = (root / 'scripts/router.in').read_text()
online = router.split('    cd "$stage"\n', 1)[1].split('    if [ "$mode"', 1)[0]
offline = (root / 'scripts/offline.py').read_text().split('echo "Q UPLOAD"\n', 1)[1].split('echo "Q SETUP"', 1)[0]
for tier in ('lite', 'full'):
    for extract in (online, offline):
        with tempfile.TemporaryDirectory() as tmp:
            d = Path(tmp)
            (d / 'archive').write_bytes(blob)
            script = f'set -eu\ntier={tier}\narchive=archive\nfail() {{ exit 1; }}\n' + extract + '\n' + setup
            subprocess.run(['sh', '-c', script, 'setup', 'locked'], input=blob, cwd=d, check=True, timeout=10)
            pkg = d / 'pkg'
            assert (pkg / 'full').is_file() == (tier == 'full')
            assert (d / 'full').exists() == (tier == 'full')
            source = 'geosite-full.dat' if tier == 'full' else 'geosite.dat'
            site = (root / 'rules' / source).read_bytes()
            assert (pkg / 'geosite.dat').read_bytes() == site
            assert json.loads((pkg / 'geo.json').read_text())['site'] == build.digest(site)[:12]
