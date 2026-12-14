#!/bin/sh
# Runs Go tests the way CI does and fails if a test skipped that is not on a
# list. A skipped test prints nothing wrong and proves nothing, so a run that
# quietly skips what it was meant to check must not pass.
#
# Usage: ci-test.sh <list of allowed skips> <go test arguments...>
set -eu

if [ "$#" -lt 2 ]; then
    printf '%s\n' 'Usage: ci-test.sh <allowed skips> <go test arguments...>' >&2
    exit 2
fi
allowed=$1
shift

results=$(mktemp)
skipped=$(mktemp)
trap 'rm -f "$results" "$skipped"' EXIT

status=0
go test -json "$@" > "$results" || status=$?

# Each package's verdict, and everything a failed test printed.
jq -rs '
  (map(select(.Action == "fail" and .Test != null) | {p: .Package, t: .Test})) as $failed
  | .[]
  | select(.Action == "output")
  | select(.Test == null or ([{p: .Package, t: .Test}] | inside($failed)))
  | .Output' "$results" | sed '/^$/d'

if [ "$status" -ne 0 ]; then
    printf '%s\n' 'The tests failed.' >&2
    exit "$status"
fi

passed=$(jq -r 'select(.Action == "pass" and .Test != null) | .Test' "$results" | wc -l | tr -d ' ')
if [ "$passed" -eq 0 ]; then
    printf '%s\n' 'No test passed, so nothing was checked.' >&2
    exit 1
fi

jq -r 'select(.Action == "skip" and .Test != null)
  | "\(.Package | sub("^github.com/AMohamed0/relay/"; "")) \(.Test)"' "$results" | sort -u > "$skipped"

unlisted=0
while IFS= read -r test; do
    if ! grep -v -e '^#' -e '^$' "$allowed" | grep -Fqx -- "$test"; then
        printf 'Skipped, and not on the list in %s: %s\n' "$allowed" "$test" >&2
        unlisted=1
    fi
done < "$skipped"
if [ "$unlisted" -ne 0 ]; then
    printf '%s\n' 'A test that skips proves nothing. Give it what it needs, or list it with the reason.' >&2
    exit 1
fi
printf '%s tests passed. %s skipped, all listed.\n' "$passed" "$(wc -l < "$skipped" | tr -d ' ')"
