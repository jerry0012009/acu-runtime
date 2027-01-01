"""Run on the release host with the new tag while Desktop release is building."""
from concurrent.futures import ThreadPoolExecutor
import json
from pathlib import Path
import re
import runpy
import subprocess
import sys
import time

repo = 'jerry0012009/acu-runtime'
tag, = sys.argv[1:]
if not re.fullmatch(r'v\d+\.\d+\.\d+', tag):
    sys.exit('Expected a Runtime release tag')
version = tag[1:]
host = runpy.run_path(str(Path.home() / '.config/acu/sync-runtime-oss.py'))
installers = [f'ACU-Runtime-{version}-windows-amd64-Setup.exe']
installers += [f'ACU-Runtime-{version}-macos-{arch}.{suffix}'
               for suffix in ('dmg', 'app.zip') for arch in ('arm64', 'amd64')]
office = [f'ACU-Office-{version}-{platform}.zip' for platform in ('windows-amd64', 'darwin-arm64', 'darwin-amd64')]
manifest = 'SHA256SUMS.txt'

# Draft assets are visible to the authenticated release host before latest changes.
deadline = time.monotonic() + 3600
while time.monotonic() < deadline:
    releases = json.loads(subprocess.check_output(['gh', 'api', f'repos/{repo}/releases?per_page=5']))
    draft = next((r for r in releases if r['tag_name'] == tag), None)
    if draft and not draft['draft']:
        sys.exit('Already published; use the normal published-release sync')
    if draft:
        digests = {a['name']: a['digest'][7:] for a in draft['assets']
                   if a['state'] == 'uploaded' and re.fullmatch(r'sha256:[a-f0-9]{64}', a.get('digest') or '')}
        if all(name in digests for name in installers + office + [manifest]):
            break
    time.sleep(10)
else:
    sys.exit('No completed draft found')


def mirror(name):
    host['sync_release'](repo, tag, 'acu-runtime', wanted_names={name}, expected_sha=digests)


with ThreadPoolExecutor(max_workers=3) as pool:
    list(pool.map(mirror, installers + office))
mirror(manifest)
