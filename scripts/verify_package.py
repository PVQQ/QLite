"""Check the exact archive, including what the v0.5.x updater can stage."""
import argparse
import hashlib
import io
from pathlib import Path
import subprocess
import tarfile
import tempfile
import zipfile

from build import ROOT, VERSIONS
from pin import pins


def check_package(arch, installer, owner):
    archive = ROOT / 'build' / f'q-lite-{arch}.tgz'
    blob = archive.read_bytes()
    digest = hashlib.sha256(blob).hexdigest()
    # Already deployed web updaters cannot download a larger bundle.
    if not 0 < len(blob) <= 17 << 20:
        raise ValueError(f'{arch} exceeds the v0.5.x web download limit')
    expected = f'https://github.com/{owner}/QLite/releases/download/v{VERSIONS[arch]}/{archive.name}'
    if pins(installer).get(arch) != (expected, digest):
        raise ValueError(f'{arch} installer does not match build')
    checks = (ROOT / 'scripts/preflight.sh').read_bytes()
    if checks.rstrip() not in installer.encode():
        raise ValueError('unexpected online preflight')
    offline = ROOT / 'build' / f'Q-Lite-{arch.upper()}.pyz'
    with zipfile.ZipFile(offline) as z:
        for name, data in [('payload.tgz', blob), ('platform', arch.encode()), ('digest', digest.encode()),
                           ('preflight.sh', checks), ('__main__.py', (ROOT / 'scripts/offline.py').read_bytes())]:
            if z.read(name) != data:
                raise ValueError(f'unexpected {name} in offline package')
    expected_worker = (ROOT / 'scripts/upgrade.sh').read_bytes().replace(b'@CHECKS@', checks.rstrip())
    # Account for both GEO files before setup replaces the small one. Round
    # every file up to a 4 KiB block, including directories and both manifests.
    with tarfile.open(fileobj=io.BytesIO(blob)) as tar:
        if tar.extractfile('pkg/upgrade.sh').read() != expected_worker:
            raise ValueError('unexpected web preflight')
        if tar.extractfile('install.sh').read() != (ROOT / 'scripts/install.sh').read_bytes():
            raise ValueError('unexpected setup script')
        if tar.extractfile('pkg/policy').read() != (ROOT / 'root/usr/lib/q-lite/policy').read_bytes():
            raise ValueError('missing or unexpected device rules')
        for tier, limit in [('lite', 44800), ('full', 49152)]:
            members = [m for m in tar if tier == 'full' or m.name.split('/')[0] != 'full']
            peak = sum(max(1, (m.size + 4095) // 4096) * 4 for m in members)
            print(f'BUDGET {arch} {tier} archive={len(blob)} peakKiB={peak} limitKiB={limit}')
            if peak > limit:
                raise ValueError(f'{arch} {tier} exceeds legacy preflight budget')
            with tempfile.TemporaryDirectory() as temp:
                tar.extractall(temp, members=members, filter='data')
                manifests = ['manifest'] + (['full/manifest'] if tier == 'full' else [])
                for manifest in manifests:
                    subprocess.run(['sha256sum', '--quiet', '-c', manifest], cwd=temp, check=True)
                for path in ['pkg/upgrade.sh', 'install.sh']:
                    subprocess.run(['sh', '-n', path], cwd=temp, check=True)
                for path in ['pkg/control', 'pkg/xray', 'pkg/run', 'pkg/firewall', 'pkg/firewall6']:
                    if not (Path(temp) / path).stat().st_mode & 0o111:
                        raise ValueError(f'{path} is not executable')
    print(f'{digest}  build/{archive.name}')
    print(f'{hashlib.sha256(offline.read_bytes()).hexdigest()}  build/{offline.name}')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--platform', choices=VERSIONS, required=True)
    parser.add_argument('--installer', type=Path, default=ROOT / 'build/install.sh')
    parser.add_argument('--owner', default='PVQQ')
    args = parser.parse_args()
    check_package(args.platform, args.installer.read_text(), args.owner)
