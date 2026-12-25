"""Build the Xray core for each platform from a pinned source archive."""
import hashlib
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile
import urllib.request

REV = 'cb0b20ee851d7fd68a903756b0c6ae3cd6486349'
URL = f'https://codeload.github.com/XTLS/Xray-core/tar.gz/{REV}'
SHA = 'a55f21461fa9846cdd365be2664b1a575d72c1b0c9d5c0c386e799bda6cf99cd'
# Package name: Go target, and the SHA-256 of the core it must produce.
PLATFORMS = {
    'mips': (dict(GOARCH='mips', GOMIPS='softfloat'), '201f13c14f90ce26d2a77a46f01aa8c3b2ae3121fc668ddb46032346a80699ad'),
    'mipsel': (dict(GOARCH='mipsle', GOMIPS='softfloat'), '8c537460001c852c2753168647bb328c87e1e4f4d129cce04a6497152a82f04a'),
    'arm32': (dict(GOARCH='arm', GOARM='7'), '99b7d529c40e9386d9b13e41dccff9f922ce5decc975be811faa4ba6e057d235'),
    'arm64': (dict(GOARCH='arm64', GOARM64='v8.0'), 'f6e3ccdcd2bde002ce6ac91676559c5fd2f04d3f61fa888c9b7fa6451681463a'),
}


def build_core(pkg, archive=None, platform='mips'):
    """Build only from the pinned upstream archive, without changes."""
    target, core_sha = PLATFORMS[platform]
    with tempfile.TemporaryDirectory() as tmp:
        base = Path(tmp)
        if archive is None:
            archive = base / 'src.tar.gz'
            with urllib.request.urlopen(URL, timeout=120) as resp:
                archive.write_bytes(resp.read())
        if hashlib.sha256(archive.read_bytes()).hexdigest() != SHA:
            raise ValueError('wrong Xray source archive')
        with tarfile.open(archive) as tar:
            tar.extractall(base, filter='data')
        src = base / f'Xray-core-{REV}'
        env = dict(os.environ, GOOS='linux', CGO_ENABLED='0', GOWORK='off', GOFLAGS='', **target)
        stamp = f'{REV[:7]}-qlite'
        subprocess.run(['go', 'build', '-trimpath', '-buildvcs=false', '-mod=readonly',
                        '-gcflags=-l=4', '-ldflags=-s -w -buildid= -X github.com/xtls/xray-core/core.build=' + stamp,
                        '-o', str((pkg / 'xray').resolve()), './main'], cwd=src, env=env, check=True)
        if hashlib.sha256((pkg / 'xray').read_bytes()).hexdigest() != core_sha:
            raise ValueError(f'unexpected {platform} binary, use Go 1.27.5 with the pinned Xray sources')
        (pkg / 'XRAY-LICENSE').write_bytes((src / 'LICENSE').read_bytes())
