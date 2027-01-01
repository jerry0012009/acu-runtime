"""Package the staged native dependencies once, retaining executable modes."""
import hashlib
from pathlib import Path
import shutil
import sys
import zipfile

root, archive = map(Path, sys.argv[1:])
archive.parent.mkdir(parents=True, exist_ok=True)
with zipfile.ZipFile(archive, 'w') as package:
    for path in sorted(root.rglob('*')):
        if path.is_symlink():
            raise ValueError(f'Unexpected Office symlink: {path}')
        if path.is_dir():
            continue
        entry = zipfile.ZipInfo.from_file(path, path.relative_to(root).as_posix())
        # A rebuild with identical dependencies can reuse the verified cache.
        entry.date_time = (1980, 1, 1, 0, 0, 0)
        entry.compress_type = zipfile.ZIP_DEFLATED
        with path.open('rb') as src, package.open(entry, 'w') as dst:
            shutil.copyfileobj(src, dst)
with archive.open('rb') as src:
    digest = hashlib.sha256()
    for chunk in iter(lambda: src.read(1024 * 1024), b''):
        digest.update(chunk)
    print(digest.hexdigest())
