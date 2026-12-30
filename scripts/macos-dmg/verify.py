"""Check the final read-only image, using parsers independent of layout.py."""

import hashlib
import os
from pathlib import Path
import plistlib
import subprocess
import sys

from ds_store import DSStore
from mac_alias import Alias


def verify_layout(root):
    with DSStore.open(str(root / '.DS_Store'), 'r') as store:
        window = store['.']['bwsp']
        assert window['WindowBounds'] == '{{250, 140}, {680, 438}}', window
        for key in ('ShowToolbar', 'ShowStatusBar', 'ShowPathbar', 'ShowSidebar',
                    'ShowTabView', 'ContainerShowSidebar', 'PreviewPaneVisibility'):
            assert window[key] is False, window
        assert store['.']['icvl'] == store['.']['vstl'] == (b'type', b'icnv')
        icons = store['.']['icvp']
        assert icons['arrangeBy'] == 'none' and icons['labelOnBottom'] is True
        assert icons['scrollPositionX'] == icons['scrollPositionY'] == 0
        assert icons['iconSize'] == 128 and icons['textSize'] == 16
        assert icons['backgroundType'] == 2
        assert store['ACU Runtime.app']['Iloc'] == (174, 99)
        assert store['Applications']['Iloc'] == (511, 99)
        alias = Alias.from_bytes(icons['backgroundImageAlias'])
        print('Finder:', window, 'icnv, 128/16 pt, (174,99) -> (511,99), scroll (0,0)')

    assert alias.volume.name == 'ACU Runtime' and alias.volume.posix_path == '/Volumes/ACU Runtime'
    assert alias.target.posix_path == '/.background/layout.tiff'
    background = root / alias.target.posix_path.lstrip('/')
    assert alias.target.cnid == background.stat().st_ino
    assert alias.target.folder_cnid == background.parent.stat().st_ino
    digest = hashlib.sha256(background.read_bytes()).hexdigest()
    assert digest == '9d96d1c55d3eccd996ebf1cc6a2639bc7e64a654a05433fc5d0e9623287a1da1', digest
    print('Background:', alias.volume.name, alias.target.posix_path, alias.target.cnid, digest)


def verify(root, source):
    assert os.statvfs(root).f_flag & os.ST_RDONLY
    visible = sorted(p.name for p in root.iterdir() if not p.name.startswith('.'))
    assert visible == ['ACU Runtime.app', 'Applications'], visible
    assert os.readlink(root / 'Applications') == '/Applications'
    app = root / 'ACU Runtime.app'
    assert app.is_dir() and not app.is_symlink()
    subprocess.run(['diff', '-r', source, app], check=True)
    subprocess.run(['codesign', '--verify', '--deep', '--strict', app], check=True)
    # Finder hides the .app extension for bundles natively; do not mutate the
    # signed application with SetFile/FinderInfo just to duplicate that UI.
    print('Read-only:', root, visible, 'Applications -> /Applications; signed bundle matches build; bundle extension native')
    verify_layout(root)


if __name__ == '__main__':
    image, source, screenshot = sys.argv[1:]
    info = subprocess.check_output(['hdiutil', 'attach', '-readonly', '-noautoopen', '-plist', image])
    entities = plistlib.loads(info)['system-entities']
    try:
        root, = [Path(e['mount-point']) for e in entities if 'mount-point' in e]
        assert root.name == 'ACU Runtime', root
        verify(root, source)
        # A hosted runner may lack a GUI session or Screen Recording permission.
        try:
            subprocess.run(['open', root], check=True, timeout=10)
            subprocess.run(['swift', Path(__file__).with_name('capture.swift'), root.name, screenshot],
                           check=True, timeout=60)
        except subprocess.SubprocessError as error:
            print('::warning::Finder screenshot unavailable:', error)
    finally:
        subprocess.run(['hdiutil', 'detach', entities[0]['dev-entry']], check=True)
