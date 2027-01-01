#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
[[ "$(uname -s)" == Darwin ]] || { echo 'Build on macOS with Xcode command line tools.' >&2; exit 1; }
arch="$(go env GOARCH)"
[[ "$arch" == arm64 || "$arch" == amd64 ]]
version="$(sed -n 's/^const appVersion = "\([^"]*\)"/\1/p' update.go)"
out="$PWD/dist/darwin-$arch"
app="$out/ACU Runtime.app"
mkdir -p "$app/Contents/MacOS/kernel" "$app/Contents/Resources"
export CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=12.0
go build -tags desktop,production -trimpath -o "$app/Contents/MacOS/ACU Runtime" .
"$app/Contents/MacOS/ACU Runtime" --kernel-release-json > "$out/kernel-release.json"
python3 - "$out/kernel-release.json" "$app" "$version" <<'PY'
import json, pathlib, plistlib, sys
sys.path.insert(0, 'scripts')
from importlib import import_module
download = import_module('download-release').download
manifest = json.loads(pathlib.Path(sys.argv[1]).read_text())
app = pathlib.Path(sys.argv[2])
kernel = app / 'Contents/MacOS/kernel/acu-kernel'
download('yetone/magpie', manifest['version'], manifest['name'], manifest['sha256'], kernel)
kernel.chmod(0o755)
plist = dict(CFBundleName='ACU Runtime', CFBundleDisplayName='ACU Runtime',
             CFBundleIdentifier='com.acucompute.runtime', CFBundleExecutable='ACU Runtime',
             CFBundlePackageType='APPL', CFBundleShortVersionString=sys.argv[3],
             CFBundleVersion=sys.argv[3], CFBundleIconFile='AppIcon',
             LSMinimumSystemVersion='12.0', NSHighResolutionCapable=True,
             NSAppTransportSecurity={'NSAllowsLocalNetworking': True})
with (app / 'Contents/Info.plist').open('wb') as output:
    plistlib.dump(plist, output)
PY
target="$app/Contents/Resources/office"
mkdir -p "$target"
cp office/package*.json "$target/"
stage="$PWD/office/stage.mjs"
(
    cd "$target"
    unset GH_TOKEN GITHUB_TOKEN
    npm ci --ignore-scripts --no-bin-links --no-audit --no-fund
    node "$stage" darwin "$arch"
    ./bin/node --version
    node_modules/@anthropic-ai/claude-agent-sdk-darwin-*/claude --version
    node --check paseo.mjs
    test -f node_modules/@getpaseo/server/dist/server/web-ui/index.html
)
cp web/THIRD-PARTY-NOTICES.txt "$app/Contents/Resources/"
icons="$out/AppIcon.iconset"
mkdir -p "$icons"
for size in 16 32 128 256 512; do
    sips -z "$size" "$size" acu-runtime-icon.png --out "$icons/icon_${size}x${size}.png" >/dev/null
    double=$((size * 2))
    sips -z "$double" "$double" acu-runtime-icon.png --out "$icons/icon_${size}x${size}@2x.png" >/dev/null
done
iconutil -c icns "$icons" -o "$app/Contents/Resources/AppIcon.icns"
unexpected_entries="$(find "$app" ! -type f ! -type d -print)"
if [[ -n "$unexpected_entries" ]]; then
    printf 'Mac update package contains links or special files:\n%s\n' "$unexpected_entries" >&2
    exit 1
fi
# Ad-hoc signatures allow Apple Silicon execution; these are not Developer ID notarization.
codesign --force --sign - "$app/Contents/MacOS/kernel/acu-kernel"
codesign --force --sign - "$app"
codesign --verify --deep --strict --verbose=2 "$app"
plutil -lint "$app/Contents/Info.plist"
bash scripts/smoke-macos.sh "$app" "$version"
mkdir -p dist/release
if [[ "${1:-}" == --release ]]; then
    ditto -c -k --sequesterRsrc --keepParent "$app" "dist/release/ACU-Runtime-$version-macos-$arch-Offline.app.zip"
    digest=$(python3 scripts/package-office.py "$target" "dist/release/ACU-Office-$version-darwin-$arch.zip")
    [[ "$digest" =~ ^[0-9a-f]{64}$ ]]
    full="$app"
    app="$out/update/ACU Runtime.app"
    mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
    cp "$full/Contents/Info.plist" "$app/Contents/"
    cp "$full/Contents/Resources/"{AppIcon.icns,THIRD-PARTY-NOTICES.txt} "$app/Contents/Resources/"
    ditto "$full/Contents/MacOS/kernel" "$app/Contents/MacOS/kernel"
    go build -tags desktop,production -trimpath -ldflags "-X main.officePackageSHA=$digest" -o "$app/Contents/MacOS/ACU Runtime" .
    codesign --force --sign - "$app"
    codesign --verify --deep --strict --verbose=2 "$app"
fi
ditto -c -k --sequesterRsrc --keepParent "$app" "dist/release/ACU-Runtime-$version-macos-$arch.app.zip"
image="dist/release/ACU-Runtime-$version-macos-$arch.dmg"
bash scripts/macos-dmg/package.sh "$app" "$image"
