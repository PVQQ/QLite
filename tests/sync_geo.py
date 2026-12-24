"""Release inputs stay coherent even when the rolling tag changes."""
import hashlib
import os
import urllib.request
import json
from pathlib import Path
import sys
import tempfile
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'scripts'))
import sync_geo as geo

# API authentication must not reach a signed download or a redirected host.
with patch.dict(os.environ, GH_TOKEN='test-token'), patch.object(geo.urllib.request, 'urlopen') as open_url:
    response = open_url.return_value.__enter__.return_value
    response.url = geo.LATEST
    response.read.return_value = b'ok'
    geo.fetch(geo.LATEST, 16)
    req = open_url.call_args.args[0]
    assert req.get_header('Authorization') == 'Bearer test-token'
    redirected = urllib.request.HTTPRedirectHandler().redirect_request(
        req, None, 302, 'redirect', {}, 'https://example.org/asset')
    assert not redirected.has_header('Authorization')
    geo.fetch(geo.PROJECT + '/releases/download/latest/geosite.dat', 16)
    assert not open_url.call_args.args[0].has_header('Authorization')

data = {}
for i, name in enumerate(geo.FILES):
    data[name] = bytes([10, 1, i])
    data[name+'.sha256sum'] = hashlib.sha256(data[name]).hexdigest().encode() + b'  file\n'


def fetch(url, limit):
    if url == geo.LATEST:
        assets = [{'id': i, 'name': name, 'digest': 'sha256:' + hashlib.sha256(body).hexdigest()}
                  for i, (name, body) in enumerate(data.items())]
        return json.dumps(dict(tag_name='latest', draft=False, prerelease=False, id=1,
                               published_at='2026-12-01T00:00:00Z', assets=assets)).encode()
    return data[url.rsplit('/', 1)[1]]


with tempfile.TemporaryDirectory() as tmp, patch.object(geo, 'fetch', fetch):
    root = Path(tmp)
    (root/'rules').mkdir()
    readme = root/'README.md'
    readme.write_text('Title\n<!-- core-geo -->\nold\n<!-- /core-geo -->\nKeep this table.\n')
    geo.sync(root)
    # A later upstream rebuild (even with the same bytes) must not affect publishing.
    with patch.object(geo, 'fetch', side_effect=AssertionError('network during offline check')):
        geo.sync(root, check=True)
    assert '当前源码' in readme.read_text()
    assert geo.VERSION in readme.read_text() and '2026-12-01 UTC' in readme.read_text()
    assert readme.read_text().endswith('Keep this table.\n')
    for src, (dest, _) in geo.FILES.items():
        assert (root/'rules'/dest).read_bytes() == data[src]

    def fails(check=False):
        before = {f: f.read_bytes() for f in root.rglob('*') if f.is_file()}
        try:
            geo.sync(root, check=check)
        except ValueError:
            assert before == {f: f.read_bytes() for f in root.rglob('*') if f.is_file()}
        else:
            raise AssertionError('accepted stale or inconsistent release inputs')

    with patch.dict(data, {'geosite.dat.sha256sum': b'bad'}):
        fails()
    snapshot = geo.latest()
    with patch.object(geo, 'latest', side_effect=[snapshot, (2, *snapshot[1:])]):
        fails()
    with patch.object(geo, 'latest', return_value=snapshot), patch.dict(data, {'geoip-lite.dat': b'bad'}):
        fails()
    with patch.object(geo, 'VERSION', 'next'):
        fails(True)
        geo.sync(root)
        assert 'Xray-core vnext' in readme.read_text()
    (root/'rules/geoip.dat').write_bytes(b'changed')
    fails(True)
    readme.write_text('missing markers')
    fails()
