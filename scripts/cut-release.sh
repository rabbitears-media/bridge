#!/usr/bin/env bash
# Tags origin/main v1.0.<commit count> once ci is green there; the tag starts
# release.yaml. The version is MAJOR_MINOR and the commit count, so there is no
# bump to choose. bridge/Makefile reads MAJOR_MINOR from here.
#
# Usage: cut-release.sh                  the version and its state
#        cut-release.sh --yes            tag and push
#        cut-release.sh --check <tag>    fail unless the tag is HEAD's version
set -euo pipefail
cd "$(dirname "$0")/.."

MAJOR_MINOR=1.0
# What ships in a release. The web build rides in the bridge binary.
PATHS=(bridge web changelog-bridge.json)

die() { echo "error: $*" >&2; exit 1; }

# version_at <ref>
version_at() {
    [ "$(git rev-parse --is-shallow-repository)" = false ] ||
        die "a shallow clone cannot count commits; fetch the full history"
    echo "$MAJOR_MINOR.$(git rev-list --count "$1")"
}

# state_of: one line saying whether origin/main can be tagged, ending in the
# tag when it can. Returns 0 when it can, 1 when there is nothing to release,
# 2 when the version cannot be read.
state_of() {
    local v tag newest
    v="$(version_at origin/main)" || return 2
    tag="v$v"
    if git rev-parse --quiet --verify "refs/tags/$tag" >/dev/null; then
        echo "$v is released"
        return 1
    fi
    newest="$(git tag --list 'v[0-9]*.[0-9]*.[0-9]*' | sed 's/^v//' | sort -V | tail -1)"
    if [ -n "$newest" ] && git diff --quiet "v$newest" origin/main -- "${PATHS[@]}"; then
        echo "nothing in the bridge has changed since v$newest"
        return 1
    fi
    echo "$v is ready: $tag"
}

if [ "${1:-}" = "--check" ]; then
    tag="${2:?usage: cut-release.sh --check <tag>}"
    v="$(version_at HEAD)"
    [ "$tag" = "v$v" ] || die "$tag is not v$v, the version of HEAD"
    exit 0
fi

confirmed=""
case "$*" in
    "") ;;
    --yes) confirmed=1 ;;
    *) die "usage: cut-release.sh [--yes] | --check <tag>" ;;
esac

git fetch origin main --tags --quiet

rc=0
state="$(state_of)" || rc=$?
[ -z "$state" ] || echo "$state"
[ "$rc" -ne 2 ] || die "no version for origin/main"
if [ "$rc" -ne 0 ]; then
    [ -z "$confirmed" ] || die "nothing is ready to release"
    exit 0
fi
tag="${state##* }"
[ -n "$confirmed" ] || { echo "usage: make release"; exit 0; }

# A tag vouches that its commit passed ci, so ci is checked before the tag
# exists. release.yaml checks again but never waits.
sha="$(git rev-parse origin/main)"
echo "tagging origin/main at ${sha:0:8}: $(git log -1 --format=%s "$sha")"
command -v gh >/dev/null 2>&1 || die "gh is required to verify ci before tagging (brew install gh)"

# A run record appears a beat after the push that created it.
deadline=$((SECONDS + 120))
while :; do
    run="$(gh run list --workflow ci.yaml --branch main --commit "$sha" --limit 1 \
        --json databaseId,status,conclusion,url \
        --jq '.[0] // empty | [.databaseId, .status, .conclusion // "pending", .url] | @tsv')" ||
        die "could not query ci runs; check 'gh auth status'"
    [ -n "$run" ] && break
    [ "$SECONDS" -lt "$deadline" ] || die "no ci run for ${sha:0:8} on main after 120s; is the commit pushed?"
    sleep 5
done
IFS=$'\t' read -r run_id run_status run_conclusion run_url <<< "$run"

if [ "$run_status" != "completed" ]; then
    echo "waiting for ci on ${sha:0:8}: $run_url"
    gh run watch "$run_id" --exit-status || die "ci failed; no tag created: $run_url"
elif [ "$run_conclusion" != "success" ]; then
    die "ci concluded '$run_conclusion'; no tag created: $run_url"
fi

# main can move while ci runs; the tag belongs on the commit that run vouched for.
git fetch origin main --quiet
[ "$(git rev-parse origin/main)" = "$sha" ] || die "origin/main moved while ci ran; no tag created"

git tag --annotate "$tag" --message "$tag" "$sha"
git push origin "$tag"
echo "pushed $tag"
