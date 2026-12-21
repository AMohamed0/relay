#!/bin/sh
# Triggers the GitHub Actions release workflow on main and follows it.
#
# Environment:
#   VERSION  Optional MAJOR.MINOR.PATCH version (default: computed from commits)
#   DRY_RUN  Set to 1 or true to plan without tagging or publishing
#   FULL     Set to 0 or false to skip the pre-release full Linux and Mac check suite (default: 1)
set -eu

version=${VERSION:-}
dry_run=false
case "${DRY_RUN:-}" in
    1|true|yes|TRUE|YES) dry_run=true ;;
    ""|0|false|no|FALSE|NO) dry_run=false ;;
    *)
        printf 'DRY_RUN must be 1/true or 0/false, got %s\n' "$DRY_RUN" >&2
        exit 2
        ;;
esac

full_checks=true
case "${FULL:-}" in
    ""|1|true|yes|TRUE|YES) full_checks=true ;;
    0|false|no|FALSE|NO) full_checks=false ;;
    *)
        printf 'FULL must be 1/true or 0/false, got %s\n' "$FULL" >&2
        exit 2
        ;;
esac

before=$(gh run list --workflow release.yml --branch main --limit 1 --json databaseId --jq '.[0].databaseId // 0')
if [ -n "$version" ]; then
    gh workflow run release.yml --ref main -f "version=$version" -f "dry_run=$dry_run" -f "full_checks=$full_checks"
else
    gh workflow run release.yml --ref main -f "dry_run=$dry_run" -f "full_checks=$full_checks"
fi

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
    printf 'Started release.yml on main, but could not find its run ID yet. Check GitHub Actions.\n' >&2
    exit 1
fi

printf 'Following release run %s...\n' "$run_id"
gh run watch "$run_id" --exit-status
