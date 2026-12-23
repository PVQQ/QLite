"""Pin the router installer to the verified package in a release repository."""
import argparse
import hashlib
import os
import re
from pathlib import Path

from build import VERSIONS

root = Path(__file__).resolve().parents[1]
PLATFORMS = ('mips', 'mipsel', 'arm32', 'arm64')


def pins(script):
    """Return the address and SHA-256 that an installer uses for each platform."""
    return {name: (url, digest) for name, url, digest in
            re.findall(r"^        (\w+)\) url='([^']*)'\n            sha='([0-9a-f]*)' ;;$", script, re.M)}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('revision', help='release tag (vX.Y.Z) or full package commit hash')
    parser.add_argument('--platform', action='append', choices=PLATFORMS, required=True,
                        help='package to pin to this revision, may be repeated. Others keep the '
                             'version in the live installer')
    parser.add_argument('--owner', default=os.getenv('GITHUB_REPOSITORY_OWNER'),
                        help='trusted owner of the QLite repository')
    parser.add_argument('--output', type=Path, default=root/'install.sh',
                        help='write a release installer separately from the live entry point')
    args = parser.parse_args()
    if re.fullmatch(r'v[0-9]+\.[0-9]+\.[0-9]+', args.revision):
        base = f'https://github.com/{args.owner}/QLite/releases/download/{args.revision}'
    elif re.fullmatch('[0-9a-f]{40}', args.revision):
        base = f'https://raw.githubusercontent.com/{args.owner}/QLite/{args.revision}'
    else:
        parser.error('expected a release tag or a full commit hash')
    if not re.fullmatch(r'[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?', args.owner or ''):
        parser.error('provide a GitHub owner with --owner or GITHUB_REPOSITORY_OWNER')

    text = (root / 'scripts/router.in').read_text(encoding='utf8')
    checks = (root / 'scripts/preflight.sh').read_text(encoding='utf8').rstrip()
    setup = (root / 'scripts/install.sh').read_text(encoding='utf8').rstrip()
    script = (text.replace('@CHECKS@', checks).replace('@SETUP@', setup))
    live = root / 'install.sh'
    current = pins(live.read_text(encoding='utf8')) if live.exists() else {}
    if set(current) != set(PLATFORMS):
        parser.error(f'cannot read the current versions in {live}')
    for platform in PLATFORMS:
        if platform in args.platform:
            package = root / f'build/q-lite-{platform}.tgz'
            url, digest = f'{base}/{package.name}', hashlib.sha256(package.read_bytes()).hexdigest()
            if url == current[platform][0]:
                if digest != current[platform][1]:
                    parser.error(f'{package.name} differs from the package released as {args.revision}')
            elif args.revision.startswith('v') and args.revision != 'v' + VERSIONS[platform]:
                parser.error(f'{platform} is at version {VERSIONS[platform]} in scripts/build.py')
        else:
            # Empty values mean that nothing is released yet, and the script says so.
            url, digest = current[platform]
        for name, old, new in zip(('address', 'SHA-256'), current[platform], (url, digest)):
            print(f'{platform} {name}:', new or 'none', 'unchanged' if new == old else f'was {old or "none"}')
        script = script.replace(f'@URL_{platform.upper()}@', url).replace(f'@DIGEST_{platform.upper()}@', digest)
    target = args.output
    target.write_text(script, encoding='utf8')
    target.chmod(0o755)


if __name__ == '__main__':
    main()
