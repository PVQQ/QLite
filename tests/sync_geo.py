"""Release inputs stay coherent even when the rolling tag changes."""
import hashlib
import json
from pathlib import Path
import sys
import tempfile
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'scripts'))
import sync_geo as geo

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
    geo.sync(root, check=True)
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
