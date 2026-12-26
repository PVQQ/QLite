"""Download the public release and derive live pins from verified bytes."""
import argparse
import hashlib
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

from build import ROOT, VERSIONS
from pin import pins


def sha(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def main(tag, platforms, owner):
    if not re.fullmatch(r'v[0-9]+\.[0-9]+\.[0-9]+', tag) or not re.fullmatch(r'[a-zA-Z0-9-]+', owner):
        raise ValueError('invalid release')
    build = ROOT / 'build'
    names = ['install.sh', 'QLite-source.tar.gz', 'SHA256SUMS']
    for arch in platforms:
        if tag != 'v' + VERSIONS[arch]:
            raise ValueError('tag does not match platform')
        names += [f'q-lite-{arch}.tgz', f'Q-Lite-{arch.upper()}.pyz']
    with tempfile.TemporaryDirectory(dir=build) as folder:
        downloaded = Path(folder)
        for name in names:
            url = f'https://github.com/{owner}/QLite/releases/download/{tag}/{name}'
            subprocess.run(['curl', '--proto', '=https', '--proto-redir', '=https', '-fsSL',
                            '--retry', '5', '--retry-all-errors', '--max-time', '180',
                            url, '-o', name], cwd=downloaded, check=True)
            if sha(downloaded / name) != sha(build / name):
                raise ValueError('release differs from local build: ' + name)
        subprocess.run(['sha256sum', '-c', 'SHA256SUMS'], cwd=downloaded, check=True)
        for arch in platforms:
            name = f'q-lite-{arch}.tgz'
            os.replace(downloaded / name, build / name)
        args = [arg for arch in platforms for arg in ('--platform', arch)]
        subprocess.run([sys.executable, '-B', 'scripts/pin.py', tag, '--owner', owner, *args],
                       cwd=ROOT, check=True)
        if (downloaded / 'install.sh').read_bytes() != (ROOT / 'install.sh').read_bytes():
            raise ValueError('generated installer differs from the release')
    # Set a shared version only when every live platform uses it.
    live = pins((ROOT / 'install.sh').read_text())
    if len(live) == 4 and all(f'/download/{tag}/' in url for url, _ in live.values()):
        path = ROOT / 'README.md'
        text, count = re.subn(r'\[下载 v[0-9.]+\]\(https://github.com/PVQQ/QLite/releases/tag/v[0-9.]+\)',
                              f'[下载 {tag}](https://github.com/{owner}/QLite/releases/tag/{tag})', path.read_text())
        if count != 1:
            raise ValueError('expected a single download link')
        path.write_text(text)
        path = ROOT / 'docs/install.md'
        path.write_text(re.sub(r'(/QLite/releases/(?:download|tag)/)v[0-9.]+', lambda m: m[1] + tag, path.read_text()))
    print('Public files verified:', len(names))
    print('Installer SHA256:', sha(ROOT / 'install.sh'))


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('tag')
    parser.add_argument('platforms', choices=VERSIONS, nargs='+')
    parser.add_argument('--owner', default='PVQQ')
    args = parser.parse_args()
    main(args.tag, args.platforms, args.owner)
