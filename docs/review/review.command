#!/bin/sh
# Open the local Relay pages in Chrome from Terminal or Finder.
set -eu

usage() {
    printf '%s\n' 'Usage: review.command [plan|desktop|usage|all]'
}

if [ "$#" -gt 1 ]; then
    usage >&2
    exit 2
fi

case ${1:-plan} in
plan) set -- Relay_Build_Plan.html ;;
desktop) set -- Relay_Desktop.html ;;
usage) set -- Relay_Usage.html ;;
all) set -- Relay_Build_Plan.html Relay_Desktop.html Relay_Usage.html ;;
-h | --help)
    usage
    exit 0
    ;;
*)
    usage >&2
    exit 2
    ;;
esac

CDPATH='' cd -P "$(dirname "$0")"
for page; do
    if [ ! -r "$page" ]; then
        printf 'Missing Relay page: %s/%s\n' "$PWD" "$page" >&2
        exit 1
    fi
done
exec /usr/bin/open -a 'Google Chrome' "$@"
