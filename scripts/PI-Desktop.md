ACU Runtime / PI-Desktop

PI-Desktop v0.25.2 (vastsa and contributors), LGPL-3.0, is an independent,
replaceable process. Source: https://github.com/vastsa/PI-Desktop/tree/b24bb2ab77b6e69bc15be2bae28c7218ed73fe8e
and PI-Desktop-0.25.2-source.tar.gz next to this download. Includes the original
agent-runtime and host-core binaries, not Electron. The headless entry point
scripts/pi-chat.mjs is LGPL-3.0. ACU changes (2026-12-28): bundle host-runtime
with this entry point and set windowsHide for both spawned processes. See
LICENSE-GPL-3 and LICENSE-LGPL-3. Modification, replacement and reverse
engineering for debugging such changes are permitted.

Build scripts and entry source: https://github.com/jerry0012009/acu-runtime
at the tag of the Runtime release containing this download. From its root on
Ubuntu 24.04 with Node 22, run `python3 scripts/build-pi-chat.py windows-amd64`
(or darwin-arm64 / darwin-amd64). For upstream builds use the release source's
Cargo.lock, pnpm-lock.yaml, patches and release workflow. Set ACU_PI_CHAT_DIR
to the absolute directory of your extracted compatible build to substitute it
for the automatic download. Mark both files in bin executable on macOS.

Node.js 22.23.1: https://nodejs.org/dist/v22.23.1/ (LICENSE-Node).
TypeBox 1.3.27: https://github.com/sinclairzx81/typebox (LICENSE-TypeBox).
