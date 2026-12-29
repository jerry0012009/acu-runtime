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
pi_arch="x64"
[[ "$arch" == arm64 ]] && pi_arch="arm64"
pi_name="PI-Desktop-0.25.2-$pi_arch-mac.zip"
if [[ "$pi_arch" == arm64 ]]; then
    pi_sha="de48cad40927d9df9c0b0dc43a992959cc9efe2881076efb6bf279fd3d90beb5"
else
    pi_sha="dfa39d166fd833aa0a68f2d695f7e441a282d9e42161640fedc63645d9e8736e"
fi
export CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=12.0
go build -tags desktop,production -trimpath -o "$app/Contents/MacOS/ACU Runtime" .
"$app/Contents/MacOS/ACU Runtime" --kernel-release-json > "$out/kernel-release.json"
python3 - "$out/kernel-release.json" "$app" "$version" "$pi_name" "$pi_sha" <<'PY'
import json, pathlib, plistlib, sys, zipfile
sys.path.insert(0, 'scripts')
from importlib import import_module
download = import_module('download-release').download
manifest = json.loads(pathlib.Path(sys.argv[1]).read_text())
app = pathlib.Path(sys.argv[2])
kernel = app / 'Contents/MacOS/kernel/acu-kernel'
download('yetone/magpie', manifest['version'], manifest['name'], manifest['sha256'], kernel)
kernel.chmod(0o755)
pi_archive = pathlib.Path('/tmp') / sys.argv[4]
download('vastsa/PI-Desktop', 'v0.25.2', sys.argv[4], sys.argv[5], pi_archive)
with zipfile.ZipFile(pi_archive) as archive:
    archive.extractall(app / 'Contents/Resources')
pi_archive.unlink()
plist = dict(CFBundleName='ACU Runtime', CFBundleDisplayName='ACU Runtime',
             CFBundleIdentifier='com.acucompute.runtime', CFBundleExecutable='ACU Runtime',
             CFBundlePackageType='APPL', CFBundleShortVersionString=sys.argv[3],
             CFBundleVersion=sys.argv[3], CFBundleIconFile='AppIcon',
             LSMinimumSystemVersion='12.0', NSHighResolutionCapable=True,
             NSAppTransportSecurity={'NSAllowsLocalNetworking': True})
with (app / 'Contents/Info.plist').open('wb') as output:
    plistlib.dump(plist, output)
PY
cp web/THIRD-PARTY-NOTICES.txt "$app/Contents/Resources/"
icons="$out/AppIcon.iconset"
mkdir -p "$icons"
for size in 16 32 128 256 512; do
    sips -z "$size" "$size" acu-runtime-icon.png --out "$icons/icon_${size}x${size}.png" >/dev/null
    double=$((size * 2))
    sips -z "$double" "$double" acu-runtime-icon.png --out "$icons/icon_${size}x${size}@2x.png" >/dev/null
done
iconutil -c icns "$icons" -o "$app/Contents/Resources/AppIcon.icns"
# Ad-hoc signatures allow Apple Silicon execution; these are not Developer ID notarization.
codesign --force --sign - "$app/Contents/MacOS/kernel/acu-kernel"
codesign --force --sign - "$app"
codesign --verify --deep --strict --verbose=2 "$app"
plutil -lint "$app/Contents/Info.plist"
bash scripts/smoke-macos.sh "$app" "$version"
mkdir -p dist/release
ditto -c -k --sequesterRsrc --keepParent "$app" "dist/release/ACU-Runtime-$version-macos-$arch.app.zip"
stage="$out/dmg"
mkdir -p "$stage"
ditto "$app" "$stage/ACU Runtime.app"
ln -sfn /Applications "$stage/Applications"
image="dist/release/ACU-Runtime-$version-macos-$arch.dmg"
# Automatic sizing can underestimate compressed third-party CLI contents.
# Reserve room from actual staged bytes, with filesystem metadata headroom.
stage_kb="$(du -sk "$stage" | awk '{print $1}')"
image_mb="$(( (stage_kb * 2 + 1023) / 1024 + 64 ))"
# DiskImages can briefly report EBUSY on shared CI hosts. Retry the same
# output without weakening signing, startup checks or packaging failures.
for attempt in 1 2 3; do
    if hdiutil create -size "${image_mb}m" -volname 'ACU Runtime' -srcfolder "$stage" -ov -format UDZO "$image"; then
        break
    fi
    [[ "$attempt" -lt 3 ]] || exit 1
    sleep 3
done
hdiutil verify "$image"
