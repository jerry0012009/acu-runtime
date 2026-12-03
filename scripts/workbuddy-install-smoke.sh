#!/usr/bin/env bash
set -euo pipefail

# These paths can affect WorkBuddy installation or its native integration.
# Ordinary frontend changes and kernel-only upgrades still run the isolated
# catalog/configuration fixtures in the release job, without installing WorkBuddy.
if git diff --quiet "$1" "$2" -- \
  ':(top,glob)workbuddy*.go' \
  ':(top,glob)agent_install*.go' \
  ':(top,glob)agent_versions*.go' \
  ':(top)desktop_build_metadata.go' \
  ':(top)install.go' \
  ':(top)cmd/setup' \
  ':(top)internal/installfiles' \
  ':(top)scripts/build-offline-windows.ps1' \
  ':(top)scripts/build-windows.ps1' \
  ':(top)scripts/build-macos.sh'; then
  printf 'false\n'
else
  # Include missing refs and diff failures as reasons to run the test.
  printf 'true\n'
fi
