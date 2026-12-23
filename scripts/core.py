"""Build the Xray core for each platform from a pinned source archive."""
import hashlib
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile
import urllib.request

REV = '676eaf66f8f05d4d558ee7a74b4736623d3feeb9'
URL = f'https://codeload.github.com/XTLS/Xray-core/tar.gz/{REV}'
SHA = 'adccbbb35f9efccae0884bfd46b9d439daee60aa543efa19e775799c74589bab'
# Package name: Go target, and the SHA-256 of the core it must produce.
PLATFORMS = {
    'mips': (dict(GOARCH='mips', GOMIPS='softfloat'), '12b56015f9a2bd66e9c75561889944289237ba49128e8c718521c2a90a58bb55'),
    'mipsel': (dict(GOARCH='mipsle', GOMIPS='softfloat'), '2fb58c0fddff4c6ecaafaa11a97fe3c144ee0624a4f9c44286243891bc0dc384'),
    'arm32': (dict(GOARCH='arm', GOARM='7'), '8270e0caf53a04cbb20136bf93beab7b94aeb7ef0f16db30ce6073e515a70c33'),
    'arm64': (dict(GOARCH='arm64', GOARM64='v8.0'), 'dc8035091702476a309448a5e67d711d9045da03585710f87ccd031ce82942f2'),
}
WORKER = 'app/proxyman/inbound/worker.go'
OLD = 'pipe.New(pipe.DiscardOverflow(), pipe.WithSizeLimit(16*1024))'


def patch(text):
    if text.count(OLD) != 1:
        raise ValueError('unexpected queue size or Xray source')
    return text.replace(OLD, OLD.replace('16*1024', '64*1024'))


def build_core(pkg, archive=None, platform='mips'):
    """Build only from the pinned upstream archive. Include the modified MPL file."""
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
        worker = src / WORKER
        worker.write_text(patch(worker.read_text()))
        env = dict(os.environ, GOOS='linux', CGO_ENABLED='0', GOWORK='off', GOFLAGS='', **target)
        stamp = f'{REV[:7]}-qlite-udp64'
        subprocess.run(['go', 'build', '-trimpath', '-buildvcs=false', '-mod=readonly',
                        '-gcflags=-l=4', '-ldflags=-s -w -buildid= -X github.com/xtls/xray-core/core.build=' + stamp,
                        '-o', str((pkg / 'xray').resolve()), './main'], cwd=src, env=env, check=True)
        if hashlib.sha256((pkg / 'xray').read_bytes()).hexdigest() != core_sha:
            raise ValueError(f'unexpected {platform} binary, use Go 1.27.5 with the pinned Xray sources')
        (pkg / 'XRAY-LICENSE').write_bytes((src / 'LICENSE').read_bytes())
        (pkg / 'worker.go').write_bytes(worker.read_bytes())
