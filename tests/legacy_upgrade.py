"""Run both deployed web installers against current setup and rollback tests."""
from pathlib import Path
import subprocess
import sys
import tempfile

repo = Path(__file__).resolve().parents[1]
with tempfile.TemporaryDirectory() as folder:
    root = Path(folder)
    (root / 'scripts').mkdir()
    (root / 'tests').mkdir()
    for p in ['scripts/install.sh', 'install.sh', 'tests/upgrade.py']:
        (root / p).write_bytes((repo / p).read_bytes())
    for tag in ('v0.5.1', 'v0.6.0'):
        old = subprocess.check_output(['git', 'show', f'{tag}:scripts/upgrade.sh'], cwd=repo)
        (root / 'scripts/upgrade.sh').write_bytes(old)
        subprocess.run([sys.executable, '-B', 'tests/upgrade.py'], cwd=root, check=True)
        print(tag, 'upgrade and rollback OK')
