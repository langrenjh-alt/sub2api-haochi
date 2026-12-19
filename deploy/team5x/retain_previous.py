"""After Vite, retain lazy routes from the preceding East v0.2.30 release."""
from pathlib import Path
import json
import re
from hashlib import sha256
import sys


def retain(manifest, previous):
    raw = manifest.read_bytes()
    if sha256(raw).hexdigest() != 'cc0c9826329a9d3b1915c580ffc66f344d3ac8e99bef91638006fc75572e2f90':
        raise ValueError('incorrect v0.2.30 manifest')
    dist = Path(__file__).resolve().parents[2] / 'backend/internal/web/dist'
    count = 0
    for key, expected in json.loads(raw)['ui'].items():
        if not re.fullmatch(r'assets/[-\w.]+', key):
            continue
        if not (previous / key).is_file():
            continue  # older bundles are supplied by the pinned --previous-assets archive
        dest = dist / key
        src = dest if dest.exists() else previous / key
        content = src.read_bytes()
        if sha256(content).hexdigest() != expected:
            raise ValueError('asset mismatch: ' + key)
        if not dest.exists():
            dest.write_bytes(content)
            count += 1
    print('retained additional previous chunks', count)


if __name__ == '__main__':
    retain(Path(sys.argv[1]), Path(sys.argv[2]))
