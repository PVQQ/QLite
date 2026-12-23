"""Verify the core patch and archive validation without network access."""
from pathlib import Path
import sys
import tempfile

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'scripts'))
import core

original = 'r, w := ' + core.OLD + '\n'
assert core.patch(original) == original.replace('16*1024', '64*1024')
for source in ('', core.OLD * 2, core.patch(original)):
    try:
        core.patch(source)
    except ValueError:
        continue
    raise AssertionError('patch must apply to one exact call')
with tempfile.TemporaryDirectory() as tmp:
    path = Path(tmp)
    archive = path / 'src.tar.gz'
    archive.write_bytes(b'wrong')
    try:
        core.build_core(path, archive)
    except ValueError as error:
        assert 'wrong Xray source' in str(error)
    else:
        raise AssertionError('wrong archive accepted')
    assert not (path / 'xray').exists()
