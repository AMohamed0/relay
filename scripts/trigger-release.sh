#!/bin/sh
# Builds Relay on this Mac and publishes it as a release from main.
#
# The app is built here and not by the workflow, because GitHub's Mac runners
# are often not available. The workflow still works out the version, writes
# the notes and creates the release, as a draft. This script attaches the app
# to that draft and publishes it.
#
# Environment:
#   VERSION  Optional MAJOR.MINOR.PATCH version (default: computed from commits)
#   DRY_RUN  Set to 1 or true to build and plan without publishing
#   FULL     Set to 1 or true to re-run the full Linux and Mac check suite first
set -eu

fail() {
    printf 'release: %s\n' "$1" >&2
    exit 1
}

dry_run=false
case "${DRY_RUN:-}" in
    1|true|yes|TRUE|YES) dry_run=true ;;
    ""|0|false|no|FALSE|NO) dry_run=false ;;
    *)
        printf 'DRY_RUN must be 1/true or 0/false, got %s\n' "$DRY_RUN" >&2
        exit 2
        ;;
esac

full_checks=false
case "${FULL:-}" in
    1|true|yes|TRUE|YES) full_checks=true ;;
    ""|0|false|no|FALSE|NO) full_checks=false ;;
    *)
        printf 'FULL must be 1/true or 0/false, got %s\n' "$FULL" >&2
        exit 2
        ;;
esac

if [ "$(uname -s)" != Darwin ] || [ "$(uname -m)" != arm64 ]; then
    fail "The app is built on this machine, which has to be an Apple Silicon Mac."
fi

# What is built has to be exactly what main holds.
git fetch --quiet --tags origin main
[ -z "$(git status --porcelain)" ] || fail "Commit or stash your changes first."
sha=$(git rev-parse HEAD)
[ "$sha" = "$(git rev-parse origin/main)" ] || fail "This checkout is not at origin/main. Switch to main and pull."

# The same rule the workflow uses. The version is then passed to it, so both
# sides name the release the same.
last_tag=$(git tag --list 'v[0-9]*.[0-9]*.[0-9]*' --sort=-v:refname | head -n 1)
if [ -n "$last_tag" ]; then
    commits=$(git log "${last_tag}..HEAD" --format=%s)
else
    commits=$(git log --format=%s)
fi
version=$(printf '%s\n' "$commits" | sh scripts/release.sh next "$last_tag" "${VERSION:-}")

printf 'Building Relay %s from %s...\n' "$version" "$sha"
VERSION=$version make app
stamped=$(plutil -extract CFBundleShortVersionString raw bin/Relay.app/Contents/Info.plist)
[ "$stamped" = "$version" ] || fail "The app says it is version $stamped, not $version."
codesign --verify --deep --strict bin/Relay.app

dist=$(mktemp -d)
trap 'rm -rf "${dist:?}"' EXIT
trap 'exit 1' HUP INT TERM
archive=Relay-v$version-darwin-arm64.zip
ditto -c -k --sequesterRsrc --keepParent bin/Relay.app "$dist/$archive"
(cd "$dist" && shasum -a 256 "$archive" > checksums.txt)

before=$(gh run list --workflow release.yml --branch main --limit 1 --json databaseId --jq '.[0].databaseId // 0')
gh workflow run release.yml --ref main -f "version=$version" -f "dry_run=$dry_run" -f "full_checks=$full_checks"

run_id=""
i=0
while [ "$i" -lt 30 ]; do
    latest=$(gh run list --workflow release.yml --branch main --limit 1 --json databaseId --jq '.[0].databaseId // 0')
    if [ -n "$latest" ] && [ "$latest" != "0" ] && [ "$latest" != "$before" ]; then
        run_id=$latest
        break
    fi
    sleep 2
    i=$((i + 1))
done

if [ -z "$run_id" ]; then
    fail "Started release.yml on main, but could not find its run. Check GitHub Actions."
fi

printf 'Following release run %s...\n' "$run_id"
gh run watch "$run_id" --exit-status

if [ "$dry_run" = true ]; then
    printf 'Dry run: built %s and planned v%s. Nothing was published.\n' "$archive" "$version"
    exit 0
fi

# The draft has to be for the commit that was built. If main moved in between,
# the draft stays a draft.
target=$(gh release view "v$version" --json isDraft,targetCommitish --jq 'select(.isDraft) | .targetCommitish')
[ "$target" = "$sha" ] || fail "The draft v$version is not for $sha. Nothing was published."

gh release upload "v$version" "$dist/$archive" "$dist/checksums.txt"
gh release edit "v$version" --draft=false --latest
printf 'Published Relay v%s\n' "$version"
