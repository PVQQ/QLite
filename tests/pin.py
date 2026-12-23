"""Exercise pinning without GitHub access or router changes."""
import hashlib
import os
import re
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

with tempfile.TemporaryDirectory() as folder:
    root = Path(folder)
    src = Path(__file__).resolve().parents[1] / 'scripts'
    (root / 'scripts').mkdir()
    for name in ('pin.py', 'router.in', 'preflight.sh', 'install.sh'):
        shutil.copy(src / name, root / 'scripts')
    (root / 'build').mkdir()
    (root / 'build/q-lite-mips.tgz').write_bytes(b'package')
    versions = root / 'scripts/build.py'
    versions.write_text("VERSIONS = {'mips': '0.1.0', 'arm64': '0.2.0'}\n")
    script = root / 'install.sh'
    rev = 'a' * 40
    env = os.environ.copy()
    env.pop('GITHUB_REPOSITORY_OWNER', None)
    def pin(*args, platforms=('mips',)):
        args += tuple(x for name in platforms for x in ('--platform', name))
        return subprocess.run([sys.executable, '-B', 'scripts/pin.py', *args], cwd=root,
                              env=env, capture_output=True).returncode
    # Without the live installer the versions of the other platforms would be lost.
    assert pin(rev, '--owner', 'test-org') != 0 and not script.exists()
    seed = re.sub('@(URL|DIGEST)_[A-Z0-9]+@', '', (src / 'router.in').read_text())
    script.write_text(seed)
    for args in [(rev,), (rev, '--owner', 'x/y'), (rev, '--owner', "evil'"),
                 ('short', '--owner', 'test-org')]:
        assert pin(*args) != 0 and script.read_text() == seed
    # Which package to switch is never a guess from what happens to be in build.
    assert pin(rev, '--owner', 'test-org', platforms=()) != 0 and script.read_text() == seed
    assert pin(rev, '--owner', 'test-org') == 0
    source = script.read_text()
    assert f'githubusercontent.com/test-org/QLite/{rev}/q-lite-mips.tgz' in source
    assert hashlib.sha256(b'package').hexdigest() in source
    subprocess.run(['sh', '-n', str(script)], check=True)
    env['GITHUB_REPOSITORY_OWNER'] = 'another-org'
    assert pin(rev) == 0 and '/another-org/QLite/' in script.read_text()

    assert pin('v0.1.0') == 0
    text = script.read_text()
    assert 'https://github.com/another-org/QLite/releases/download/v0.1.0/q-lite-mips.tgz' in text
    assert not re.search('@[A-Z0-9_]+@', text)
    # Without an ARM64 package the script refuses those routers instead of downloading nothing.
    assert "        arm64) url=''\n            sha='' ;;" in text
    # The tag has to be the version of that package.
    staged = root/'build/install.sh'
    assert pin('v0.1.1', '--output', str(staged)) != 0 and not staged.exists()
    versions.write_text("VERSIONS = {'mips': '0.1.1', 'arm64': '0.2.0'}\n")
    assert pin('v0.1.1', '--output', str(staged)) == 0
    assert staged.read_text() == text.replace('/v0.1.0/', '/v0.1.1/')
    assert script.read_text() == text
    assert pin('v0.1.0/other') != 0 and script.read_text() == text
    # The released version can be pinned again to renew the script, but never changes.
    assert pin('v0.1.0') == 0 and script.read_text() == text
    (root/'build/q-lite-mips.tgz').write_bytes(b'newer build')
    assert pin('v0.1.0') != 0 and script.read_text() == text

    # A release for one platform leaves the other on its version, whatever is in build.
    assert pin('v0.2.0', platforms=('arm64',)) != 0 and script.read_text() == text
    (root/'build/q-lite-arm64.tgz').write_bytes(b'arm64')
    assert pin('v0.2.0', platforms=('mips', 'arm64')) != 0 and script.read_text() == text
    assert pin('v0.2.0', platforms=('arm64',)) == 0
    both = script.read_text()
    arm = f"url='https://github.com/another-org/QLite/releases/download/v0.2.0/q-lite-arm64.tgz'\n            sha='{hashlib.sha256(b'arm64').hexdigest()}' ;;"
    assert both == text.replace("arm64) url=''\n            sha='' ;;", "arm64) " + arm)
    assert pin('v0.1.1') == 0
    assert script.read_text() == both.replace('/v0.1.0/', '/v0.1.1/').replace(
        hashlib.sha256(b'package').hexdigest(), hashlib.sha256(b'newer build').hexdigest())
    versions.write_text("VERSIONS = {'mips': '0.3.0', 'arm64': '0.3.0'}\n")
    assert pin('v0.3.0', platforms=('mips', 'arm64')) == 0
    assert script.read_text().count('/v0.3.0/') == 2
    subprocess.run(['sh', '-n', str(script)], check=True)
    # The first ARM32 release must preserve both existing package pins.
    (root/'build/q-lite-arm32.tgz').write_bytes(b'arm32')
    versions.write_text("VERSIONS = {'mips': '0.3.0', 'arm32': '0.4.0', 'arm64': '0.3.0'}\n")
    assert pin('v0.4.0', platforms=('arm32',)) == 0
    assert '/v0.4.0/q-lite-arm32.tgz' in script.read_text()
    assert script.read_text().count('/v0.3.0/') == 2
    assert pin('v0.4.0', platforms=('arm32',)) == 0
    before = script.read_text()
    package = root/'build/q-lite-mipsel.tgz'
    package.write_bytes(b'mipsel')
    versions.write_text("VERSIONS = {'mipsel': '0.4.1', 'arm64': '0.3.0'}\n")
    assert pin('v0.4.1', platforms=('mipsel',)) == 0
    pinned = script.read_text()
    url = 'https://github.com/another-org/QLite/releases/download/v0.4.1/q-lite-mipsel.tgz'
    digest = hashlib.sha256(b'mipsel').hexdigest()
    assert pinned == before.replace("mipsel) url=''\n            sha=''", f"mipsel) url='{url}'\n            sha='{digest}'")
    package.write_bytes(b'different')
    assert pin('v0.4.1', platforms=('mipsel',)) != 0 and script.read_text() == pinned
    # Refuse to drop a version that cannot be read.
    script.write_text(both.replace("        mips) url=", "        mips)  url="))
    before = script.read_text()
    assert pin('v0.3.0', platforms=('arm64',)) != 0 and script.read_text() == before
    # The committed entry point must match its template and built-in checks.
    repo = src.parent
    published = (repo / 'install.sh').read_text()
    made = (src / 'router.in').read_text()
    for platform in ('mips', 'mipsel', 'arm32', 'arm64'):
        url, sha = re.search(platform + r"\) url='([^']*)'\n\s+sha='([a-f0-9]{64}|)' ;;", published).groups()
        assert bool(url) == bool(sha) and (url or platform != 'mips')
        assert not url or re.fullmatch(r'https://github\.com/[A-Za-z0-9-]+/QLite/releases/download/v[0-9]+\.[0-9]+\.[0-9]+/q-lite-' + platform + r'\.tgz', url)
        made = made.replace(f'@URL_{platform.upper()}@', url).replace(f'@DIGEST_{platform.upper()}@', sha)
    assert published == (made
                         .replace('@CHECKS@', (src / 'preflight.sh').read_text().rstrip())
                         .replace('@SETUP@', (src/'install.sh').read_text().rstrip()))
