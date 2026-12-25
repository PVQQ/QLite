"""Verify the archive validation of the core without network access."""
from pathlib import Path
import sys
import tempfile

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'scripts'))
import core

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
