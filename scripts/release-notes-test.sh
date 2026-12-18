#!/usr/bin/env bash
set -euo pipefail
script="$(cd "$(dirname "$0")" && pwd)/release-notes.sh"
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
cd "$tmp"; git init -q; git config user.email t@t; git config user.name t
fail() { echo "FAIL: $*" >&2; exit 1; }
echo '[{"date":"2026-01-01","changes":["a"]}]' > changelog-ios.json
echo '[{"date":"2026-01-01","changes":["m"]}]' > changelog-macos.json
git add -A; git commit -qm 1; git tag v1.0.1
out="$("$script" v1.0.1)"
[ "$out" = $'### iOS\n- a\n\n### MacOS\n- m' ] || [ "$out" = $'### iOS\n- a\n\n### macOS\n- m' ] || fail "first: $out"
echo '[{"date":"2026-01-02","changes":["b","c"]},{"date":"2026-01-01","changes":["a"]}]' > changelog-ios.json
git commit -qam 2; git tag v1.0.2
out="$("$script" v1.0.2)"
[ "$out" = $'### iOS\n- b\n- c\n\nSince v1.0.1.' ] || fail "second: $out"
git commit -q --allow-empty -m 3; git tag v1.0.3
out="$("$script" v1.0.3)"
[ "$out" = $'No user-facing changes.\n\nSince v1.0.2.' ] || fail "empty: $out"
git rm -q changelog-macos.json; echo '[{"date":"2026-01-03","changes":["d"]}]' > changelog-ios.json
git commit -qam 4; git tag v1.0.4
out="$("$script" v1.0.4)"
[ "$out" = $'- d\n\nSince v1.0.3.' ] || fail "single file: $out"
echo '[{"date":"2026-01-05","changes":["d"]},{"date":"2026-01-03","changes":["d"]}]' > changelog-ios.json
git commit -qam 5; git tag v1.0.5
out="$("$script" v1.0.5)"
[ "$out" = $'- d\n\nSince v1.0.4.' ] || fail "repeated line: $out"
echo ok
