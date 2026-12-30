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
SetFile -a E "$mount/$volume.app"
ln -s /Applications "$mount/Applications"
mkdir "$mount/.background"
cp "$base/Finder.tiff" "$mount/.background/layout.tiff"
python3 "$base/layout.py" "$mount" "$volume"
disk_image detach "$mount"
mounted=false
disk_image convert "$work/stage.dmg" -format UDZO -ov -o "$image"
hdiutil verify "$image"
