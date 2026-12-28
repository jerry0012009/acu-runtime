"""Package the headless subset of the pinned PI-Desktop releases, never Electron."""
import hashlib
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tarfile
import tempfile
import zipfile

commit = 'b24bb2ab77b6e69bc15be2bae28c7218ed73fe8e'
version = '0.25.2'
node_version = '22.23.1'
targets = {
    'windows-amd64': ('PI-Desktop-Portable-0.25.2.zip', '19d4d1a3d84a4b9d01a58c20ce2711f5edbca1366c2788fd847e628d8e44de85',
                      'win-x64.zip', '7df0bc9375723f4a86b3aa1b7cc73342423d9677a8df4538aca31a049e309c29'),
    'darwin-arm64': ('PI-Desktop-0.25.2-arm64-mac.zip', 'de48cad40927d9df9c0b0dc43a992959cc9efe2881076efb6bf279fd3d90beb5',
                     'darwin-arm64.tar.gz', 'ef28d8fab2c0e4314522d4bb1b7173270aa3937e93b92cb7de79c112ac1fa953'),
    'darwin-amd64': ('PI-Desktop-0.25.2-x64-mac.zip', 'dfa39d166fd833aa0a68f2d695f7e441a282d9e42161640fedc63645d9e8736e',
                     'darwin-x64.tar.gz', 'b8da981b8a0b1241b70249204916da76c63573ddf5814dbd2d1e41069105cb81'),
    # Local integration tests only.
    'linux-amd64': ('pi-host-0.25.2-linux-x64.tar.gz', '2c2515869a2819417cfd3dd08ca3dfce866b79878f20bba02315c5c18d6defa7',
                    'linux-x64.tar.gz', '7a8cb04b4a1df4eaf432125324b81b29a088e73570a23259a8de1c65d07fc129'),
}
cache = Path(os.environ.get('PI_BUILD_CACHE', '.build/pi'))
cache.mkdir(parents=True, exist_ok=True)
out = Path('dist/pi')
out.mkdir(parents=True, exist_ok=True)


def get(name, url, digest):
    file = cache / name
    if not file.exists() or hashlib.sha256(file.read_bytes()).hexdigest() != digest:
        subprocess.run(['curl', '-fsSL', '--retry', '3', url, '-o', file], check=True)
    if hashlib.sha256(file.read_bytes()).hexdigest() != digest:
        raise ValueError(f'{name}: SHA-256 mismatch')
    return file


def bundle(root):
    src = get('PI-Desktop-source.tar.gz', f'https://codeload.github.com/vastsa/PI-Desktop/tar.gz/{commit}',
              'a67b214066d9a734841cc3fbc58540ac2766025cbcf4071457c106d9b3265830')
    shutil.copyfile(src, out / f'PI-Desktop-{version}-source.tar.gz')
    with tarfile.open(src) as source:
        source.extractall(root, filter='data')
    pi = root / f'PI-Desktop-{commit}'
    host = pi / 'packages/host-runtime/src'
    # The upstream desktop launcher inherits an Electron GUI process. Our Node
    # launcher must explicitly hide both console children on Windows.
    for name in ['host-process.ts', 'agent-sidecar.ts']:
        path = host / name
        text = path.read_text()
        marker = 'stdio: ["pipe", "pipe", "pipe"],'
        if text.count(marker) != 1:
            raise ValueError('Unexpected PI-Desktop child process options')
        path.write_text(text.replace(marker, 'windowsHide: true, ' + marker))
    subprocess.run(['npm', 'install', '--prefix', cache, '--ignore-scripts', '--no-audit',
                    'esbuild@0.25.12', 'typebox@1.3.27'], check=True)
    modules = cache.resolve() / 'node_modules'
    subprocess.run(['node', modules / 'esbuild/bin/esbuild', 'scripts/pi-chat.mjs', '--bundle', '--platform=node',
                    '--format=esm', '--target=node22', f'--alias:@host={host}',
                    f'--alias:@pi-desktop/shared={pi}/packages/shared/src/index.ts',
                    '--minify-whitespace', f'--outfile={root}/pi-chat.mjs'],
                   env={**os.environ, 'NODE_PATH': str(modules)}, check=True)
    return {'pi-chat.mjs': (root / 'pi-chat.mjs').read_bytes(), 'LICENSE-LGPL-3': (pi / 'LICENSE').read_bytes(),
            'LICENSE-GPL-3': Path('/usr/share/common-licenses/GPL-3').read_bytes(),
            'LICENSE-TypeBox': (modules / 'typebox/license').read_bytes(),
            'NOTICE.txt': Path('scripts/PI-Desktop.md').read_bytes()}


def package(target, files):
    name, digest, suffix, node_digest = targets[target]
    pi = get(name, f'https://github.com/vastsa/PI-Desktop/releases/download/v{version}/{name}', digest)
    node_name = f'node-v{node_version}-{suffix}'
    node = get(node_name, f'https://nodejs.org/dist/v{node_version}/{node_name}', node_digest)
    windows = target.startswith('windows')
    core = 'bin/pi-desktop-host-core' + ('.exe' if windows else '')
    if windows:
        with zipfile.ZipFile(node) as z:
            files['bin/node.exe'] = z.read(f'node-v{node_version}-win-x64/node.exe')
            files['LICENSE-Node'] = z.read(f'node-v{node_version}-win-x64/LICENSE')
    else:
        with tarfile.open(node) as t:
            prefix = node_name.removesuffix('.tar.gz') + '/'
            files['bin/node'] = t.extractfile(prefix + 'bin/node').read()
            files['LICENSE-Node'] = t.extractfile(prefix + 'LICENSE').read()
    if name.endswith('.zip'):
        prefix = 'resources/' if windows else 'PI-Desktop.app/Contents/Resources/'
        with zipfile.ZipFile(pi) as z:
            for entry in z.infolist():
                path = entry.filename.removeprefix(prefix)
                if not entry.is_dir() and (path == core or path.startswith('agent-runtime/')):
                    files[path] = z.read(entry)
    else:
        with tarfile.open(pi) as t:
            for entry in t:
                path = entry.name.removeprefix(name.removesuffix('.tar.gz') + '/')
                if entry.isfile() and (path == core or path.startswith('agent-runtime/')):
                    files[path] = t.extractfile(entry).read()
    if core not in files or 'agent-runtime/sidecar.js' not in files:
        raise ValueError('Missing PI-Desktop runtime')
    archive = out / f'PI-Chat-{version}-{target}.zip'
    with zipfile.ZipFile(archive, 'w') as z:
        for path, data in sorted(files.items()):
            z.writestr(zipfile.ZipInfo(path), data, compress_type=zipfile.ZIP_DEFLATED)
    print(archive, archive.stat().st_size, hashlib.sha256(archive.read_bytes()).hexdigest())


with tempfile.TemporaryDirectory() as work:
    common = bundle(Path(work))
    for platform in sys.argv[1:]:
        package(platform, common.copy())
