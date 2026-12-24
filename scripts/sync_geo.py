"""Freeze one verified MetaCubeX release for all Q Lite packages."""
import argparse
from datetime import date, datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import tempfile
import urllib.request

from build import ROOT, VERSION, categories

PROJECT = 'https://github.com/MetaCubeX/meta-rules-dat'
LATEST = 'https://api.github.com/repos/MetaCubeX/meta-rules-dat/releases/tags/latest'
FILES = {
    'geoip-lite.dat': ('geoip.dat', 1 << 20),
    'geosite-lite.dat': ('geosite.dat', 8 << 20),
    'geosite.dat': ('geosite-full.dat', 8 << 20),
}


def fetch(url, limit):
    request = urllib.request.Request(url)
    # Never forward credentials to release downloads or redirect destinations.
    token = os.environ.get('GH_TOKEN')
    if url == LATEST and token:
        request.add_unredirected_header('Authorization', 'Bearer ' + token)
    with urllib.request.urlopen(request, timeout=90) as response:
        if not response.url.startswith('https://'):
            raise ValueError('expected HTTPS')
        data = response.read(limit + 1)
    if not data or len(data) > limit:
        raise ValueError(f'invalid download size for {url}')
    return data


def latest():
    info = json.loads(fetch(LATEST, 2 << 20))
    if info['tag_name'] != 'latest' or info['draft'] or info['prerelease']:
        raise ValueError('expected a published latest release')
    assets = {a['name']: a for a in info['assets']}
    return info['id'], datetime.fromisoformat(info['published_at']).astimezone(timezone.utc).date(), {
        name: (assets[name]['id'], assets[name]['digest'])
        for src in FILES for name in (src, src + '.sha256sum')
    }


def download():
    # The rolling tag can change between requests. Pin both the data and
    # sidecars to the same set of GitHub asset IDs and digests.
    snapshot = latest()
    def asset(name, limit):
        data = fetch(f'{PROJECT}/releases/download/latest/{name}', limit)
        if snapshot[2][name][1] != 'sha256:' + hashlib.sha256(data).hexdigest():
            raise ValueError(f'{name}: release digest mismatch')
        return data

    files = {}
    for src, (dest, limit) in FILES.items():
        data = asset(src, limit)
        checksum = asset(src + '.sha256sum', 512).split()
        if not checksum or checksum[0] != hashlib.sha256(data).hexdigest().encode():
            raise ValueError(f'{src}: checksum mismatch')
        if not categories(data):
            raise ValueError(f'{src}: no categories')
        files[dest] = data
    if snapshot != latest():
        raise ValueError('upstream changed during download, retry')
    return snapshot[1], files


def render(root, day, files):
    readme = (root / 'README.md').read_text()
    line = (f'**Xray-core v{VERSION}** 随 Q Lite 升级。当前源码使用 [MetaCubeX GEO 快照](rules/README.md)'
            f'（{day} UTC）。')
    pattern = r'(?<=<!-- core-geo -->\n).*?(?=\n<!-- /core-geo -->)'
    if readme.count('<!-- core-geo -->') != 1 or readme.count('<!-- /core-geo -->') != 1:
        raise ValueError('missing or duplicate README markers')
    new, count = re.subn(pattern, lambda _: line, readme, flags=re.S)
    if count != 1:
        raise ValueError('invalid README markers')
    rules = f"""# 源码内置的 GEO 规则

[MetaCubeX/meta-rules-dat]({PROJECT}) · 上游快照 {day} UTC · [许可](META-LICENSE)

Lite 使用精简版 GeoIP 和 Geosite。Full 使用精简版 GeoIP 和完整版 Geosite。构建时仅重命名文件，保留原始内容。已发布的安装包请以对应版本的规则清单为准。

| 上游文件 | 仓库文件 | SHA-256 |
|---|---|---|
"""
    for src, (dest, _) in FILES.items():
        rules += f'| {src} | {dest} | {hashlib.sha256(files[dest]).hexdigest()} |\n'
    rules += '\n[手动更新、定时更新与恢复](../docs/routing.md#geo-规则更新) · [发布前同步](../docs/build.md#发布)\n'
    return {'README.md': new.encode(), 'rules/README.md': rules.encode()}


def sync(root=ROOT, check=False):
    if check:
        rules = (root / 'rules/README.md').read_text()
        day = date.fromisoformat(rules.split('上游快照 ', 1)[1].split()[0])
        files = {dest: (root / 'rules' / dest).read_bytes() for dest, _ in FILES.values()}
    else:
        day, files = download()
    outputs = render(root, day, files)
    outputs.update({'rules/' + name: data for name, data in files.items()})
    changes = {p: data for p, data in outputs.items() if not (root/p).exists() or (root/p).read_bytes() != data}
    if changes and check:
        raise ValueError('stale release metadata: ' + ', '.join(changes))
    # Stage every file before replacing any tracked input.
    with tempfile.TemporaryDirectory(dir=root) as tmp:
        for path, data in changes.items():
            staged = Path(tmp) / path
            staged.parent.mkdir(exist_ok=True)
            staged.write_bytes(data)
        for path in changes:
            (Path(tmp) / path).replace(root / path)
    print(f'GEO {day} UTC, Xray-core {VERSION}', *changes)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--check', action='store_true', help='check committed metadata offline')
    sync(check=parser.parse_args().check)
