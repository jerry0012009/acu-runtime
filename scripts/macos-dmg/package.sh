#!/bin/bash
set -euo pipefail
base="$(cd "$(dirname "$0")" && pwd)"
app="$1"
image="$2"
volume='ACU Runtime'
work="$(mktemp -d "${TMPDIR:-/tmp}/acu-dmg.XXXXXXXX")"
mount="$work/volume"
mounted=false

# DiskImages can briefly report EBUSY on shared CI hosts.
disk_image() {
    local attempt
    for attempt in 1 2 3; do
        if hdiutil "$@"; then return 0; fi
        [[ "$attempt" -lt 3 ]] || return 1
        sleep 3
    done
}
cleanup() {
    if "$mounted" && ! disk_image detach "$mount"; then
        echo "Could not unmount $mount; leaving $work intact" >&2
        return 1
    fi
    rm -rf "$work"
}
trap cleanup EXIT

# Keep headroom for compressed CLI contents and HFS+ metadata.
app_kb="$(du -sk "$app" | awk '{print $1}')"
image_mb="$(( (app_kb * 2 + 1023) / 1024 + 64 ))"
disk_image create -size "${image_mb}m" -fs HFS+ -volname "$volume" -type UDIF "$work/stage.dmg"
disk_image attach -noautoopen -nobrowse -mountpoint "$mount" "$work/stage.dmg"
mounted=true
ditto "$app" "$mount/$volume.app"
ln -s /Applications "$mount/Applications"
mkdir "$mount/.background"
cp "$base/Finder.tiff" "$mount/.background/layout.tiff"
python3 "$base/layout.py" "$mount" "$volume"
if [[ "${ACU_OFFICE_PREVIEW:-0}" == 1 ]]; then
    # The larger preview can outlast Disk Arbitration's detach timeout.
    # Only accept a late success once the exact staging image is gone.
    sync
    if ! disk_image detach "$mount"; then
        hdiutil info -plist > "$work/attached.plist"
        python3 - "$work/attached.plist" "$work/stage.dmg" <<'PYEND'
from pathlib import Path
import plistlib, sys
images = plistlib.loads(Path(sys.argv[1]).read_bytes())['images']
target = Path(sys.argv[2]).resolve()
if any(Path(image['image-path']).resolve() == target for image in images):
    raise SystemExit("Staging image remains attached")
PYEND
    fi
else
    disk_image detach "$mount"
fi
mounted=false
disk_image convert "$work/stage.dmg" -format UDZO -ov -o "$image"
hdiutil verify "$image"
