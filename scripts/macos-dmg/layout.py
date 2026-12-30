"""Write the approved Finder layout on the mounted HFS+ image before compression."""

import plistlib
from pathlib import Path
import struct
import sys


def pack(fmt, *values):
    return struct.pack('>' + fmt, *values)


def background_alias(volume, volume_date, parent_id, file_id, file_date):
    # Alias v2: use the image's HFS+ catalog IDs and canonical volume path,
    # never the build host's temporary mount point.
    folder, filename = '.background', 'layout.tiff'

    def tag(number, data):
        return pack('hH', number, len(data)) + data + bytes(len(data) % 2)

    def name(text):
        return pack('H', len(text)) + text.encode('utf-16be')

    data = pack('h28pI2shI64pII8xhhI12x', 0, volume.encode(), volume_date, b'H+', 5,
                parent_id, filename.encode(), file_id, file_date, -1, -1, 0)
    data += tag(0, folder.encode()) + tag(16, pack('Q', volume_date << 16))
    data += tag(17, pack('Q', file_date << 16)) + tag(1, pack('I', parent_id))
    data += tag(2, f'{volume}:{folder}:{filename}'.encode())
    data += tag(14, name(filename)) + tag(15, name(volume))
    data += tag(18, f'/{folder}/{filename}'.encode()) + tag(19, f'/Volumes/{volume}'.encode())
    return pack('4xHH', len(data) + 12, 2) + data + tag(-1, b'')


def finder_store(alias):
    window = dict(ShowToolbar=False, ShowStatusBar=False, ShowPathbar=False, ShowSidebar=False,
                  ShowTabView=False, ContainerShowSidebar=False, SidebarWidth=0,
                  WindowBounds='{{250, 140}, {680, 438}}', PreviewPaneVisibility=False)
    icons = dict(viewOptionsVersion=1, backgroundType=2, backgroundColorRed=1.0,
                 backgroundColorGreen=1.0, backgroundColorBlue=1.0, backgroundImageAlias=alias,
                 gridOffsetX=0.0, gridOffsetY=0.0, gridSpacing=100.0, arrangeBy='none',
                 showIconPreview=True, showItemInfo=False, labelOnBottom=True,
                 textSize=16.0, iconSize=128.0, scrollPositionX=0.0, scrollPositionY=0.0)
    records = []

    def record(name, key, kind, value):
        if kind == 'blob':
            value = pack('I', len(value)) + value
        entry = pack('I', len(name)) + name.encode('utf-16be') + key.encode() + kind.encode() + value
        records.append((name.lower(), key, entry))

    record('.', 'bwsp', 'blob', plistlib.dumps(window, fmt=plistlib.FMT_BINARY))
    record('.', 'icvp', 'blob', plistlib.dumps(icons, fmt=plistlib.FMT_BINARY))
    record('.', 'vSrn', 'long', pack('I', 1))
    record('.', 'vstl', 'type', b'icnv')
    record('.', 'icvl', 'type', b'icnv')
    for name, x in [('ACU Runtime.app', 174), ('Applications', 511)]:
        record(name, 'Iloc', 'blob', pack('IIII', x, 99, 0xffffffff, 0xffff0000))

    # The template uses a single 4 KiB DSDB leaf and a fixed Bud1 allocation map.
    leaf = pack('II', 0, len(records)) + b''.join(r[2] for r in sorted(records))
    if len(leaf) > 4096:
        raise ValueError('Finder layout exceeds one DSDB page')
    header = pack('I4sIII', 1, b'Bud1', 2048, 2048, 2048) + bytes.fromhex('0000100c000000870000200b00000000')
    descriptor = pack('IIIII', 2, 0, len(records), 1, 4096)
    addresses = pack('IIIII', 3, 0, 2048 + 11, 32 + 5, 4096 + 12) + bytes(253 * 4)
    toc = pack('I5sI', 1, b'\x04DSDB', 1)
    free = b''.join(pack('II', 1, 1 << i) if 6 <= i < 11 or 13 <= i <= 30 else bytes(4)
                    for i in range(32))
    data = (header + descriptor).ljust(2052, b'\0') + addresses + toc + free
    return data.ljust(4100, b'\0') + leaf.ljust(4096, b'\0')


if __name__ == '__main__':
    root = Path(sys.argv[1])
    background = root / '.background/layout.tiff'
    # HFS+ timestamps are seconds since 1904, not the Unix epoch.
    epoch = 2082844800
    info = background.stat()
    alias = background_alias(sys.argv[2], int(root.stat().st_birthtime) + epoch,
                             background.parent.stat().st_ino, info.st_ino, int(info.st_birthtime) + epoch)
    (root / '.DS_Store').write_bytes(finder_store(alias))
