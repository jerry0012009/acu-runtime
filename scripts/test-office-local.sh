#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
: "${ACU_OFFICE_DIR:?Supply the prepared office directory}"
export DO_NOT_TRACK=1 MAGPIE_NO_STATS=1 DISABLE_TELEMETRY=1
tmp=$(mktemp -d)
cleanup(){
  rm -rf "$tmp"
}
trap cleanup EXIT
go test -c -o "$tmp/office.test" .
mkdir -p "$tmp/bin"
cat > "$tmp/bin/codex" <<'EOF'
#!/bin/sh
exit 0
EOF
chmod +x "$tmp/bin/codex"
export HOME="$tmp" XDG_CONFIG_HOME="$tmp/config" ACU_OFFICE_NATIVE_FIXTURE=1 NO_PROXY=127.0.0.1,localhost HTTPS_PROXY=http://127.0.0.1:1 HTTP_PROXY=http://127.0.0.1:1
export PATH="$tmp/bin:$PATH"
"$tmp/office.test" -test.v -test.run '^TestOffice(NativeBridge|Boundary)$' -test.timeout 150s
