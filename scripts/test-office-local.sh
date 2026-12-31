#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
: "${ACU_KERNEL_PATH:?Supply a verified Magpie CLI}" "${ACU_OFFICE_DIR:?Supply the prepared office directory}"
export DO_NOT_TRACK=1 MAGPIE_NO_STATS=1 DISABLE_TELEMETRY=1
tmp=$(mktemp -d)
cleanup(){
  if [[ -n "${model:-}" ]];then kill "$model" || true; wait "$model" || true;fi
  if [[ -n "${gateway:-}" ]];then kill "$gateway" || true; wait "$gateway" || true;fi
  rm -rf "$tmp"
}
trap cleanup EXIT
go test -c -o "$tmp/office.test" .
export HOME="$tmp" XDG_CONFIG_HOME="$tmp/config" NO_PROXY=127.0.0.1,localhost HTTPS_PROXY=http://127.0.0.1:1 HTTP_PROXY=http://127.0.0.1:1
node scripts/office-fixture.cjs > "$tmp/model.log" &
model=$!
sleep 1
kill -0 "$model"
"$ACU_KERNEL_PATH" provider add acu-demo anthropic=http://127.0.0.1:17678 responses=http://127.0.0.1:17678/v1 key=local-demo-only models=gpt-5.4,claude-sonnet-4-6
"$ACU_KERNEL_PATH" serve > "$tmp/kernel.log" 2>&1 &
gateway=$!
sleep 1
kill -0 "$gateway"
ACU_OFFICE_FIXTURE=1 "$tmp/office.test" -test.v -test.run '^TestOffice' -test.timeout 150s
grep -q '/v1/responses gpt-5.4 true true' "$tmp/model.log"
grep -q '/v1/messages claude-sonnet-4-6 true true' "$tmp/model.log"
sort "$tmp/model.log" | uniq -c
test "$(grep -c '^POST ' "$tmp/model.log")" -eq 4
