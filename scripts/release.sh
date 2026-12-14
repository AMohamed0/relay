#!/bin/sh
# Version and release-note rules for Relay.
#
# Usage:
#   release.sh next <last-tag-or-empty> [requested-version]   # reads commit titles on stdin
#   release.sh notes                                          # reads commit titles on stdin
#   release.sh app-version [repo-dir]                         # prints version for Info.plist
set -eu

is_semver() {
    printf '%s\n' "$1" | grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
}

parse_tag() {
    case "$1" in
        v*)
            stripped=${1#v}
            if is_semver "$stripped"; then
                printf '%s\n' "$stripped"
                return 0
            fi
            ;;
    esac
    return 1
}

# Returns 0 if version $1 is strictly greater than version $2.
semver_gt() {
    awk -v a="$1" -v b="$2" 'BEGIN {
        split(a, pa, "."); split(b, pb, ".");
        for (i = 1; i <= 3; i++) {
            va = pa[i] + 0; vb = pb[i] + 0;
            if (va > vb) exit 0;
            if (va < vb) exit 1;
        }
        exit 1;
    }'
}

cmd_next() {
    if [ "$#" -lt 1 ] || [ "$#" -gt 2 ]; then
        printf 'Usage: release.sh next <last-tag-or-empty> [requested-version]\n' >&2
        exit 2
    fi
    last_tag=$1
    requested=${2:-}

    last_ver=""
    if [ -n "$last_tag" ]; then
        if ! last_ver=$(parse_tag "$last_tag"); then
            printf 'Invalid last tag %s: expected vMAJOR.MINOR.PATCH\n' "$last_tag" >&2
            exit 1
        fi
    fi

    if [ -n "$requested" ]; then
        if ! is_semver "$requested" || [ "$requested" = "0.0.0" ]; then
            printf 'Invalid version %s: use MAJOR.MINOR.PATCH without a v prefix (for example 0.2.0)\n' "$requested" >&2
            exit 1
        fi
        if [ -n "$last_ver" ] && ! semver_gt "$requested" "$last_ver"; then
            printf 'Version %s must be higher than the last release %s\n' "$requested" "$last_tag" >&2
            exit 1
        fi
        printf '%s\n' "$requested"
        return 0
    fi

    if [ -z "$last_ver" ]; then
        printf '0.1.0\n'
        return 0
    fi

    # Read commit titles from stdin and find the highest Conventional Commit bump.
    # Rank: 0 = none, 1 = patch (fix/perf), 2 = minor (feat, or ! while < 1.0), 3 = major (! while >= 1.0).
    major=${last_ver%%.*}
    rest=${last_ver#*.}
    minor=${rest%%.*}
    patch=${rest#*.}

    rank=$(awk -v major="$major" '
        BEGIN { rank = 0 }
        {
            sub(/\r$/, "")
            if ($0 == "") next
            # Match Conventional Commit title: type[(scope)][!]: description
            if ($0 !~ /^(feat|fix|perf|refactor|docs|test|chore|ci|build|revert)(\([a-z0-9][a-z0-9 ,.\/-]*\))?!?: [^ ]/) {
                next
            }
            colon = index($0, ":")
            prefix = substr($0, 1, colon - 1)
            breaking = (substr(prefix, length(prefix), 1) == "!")
            if (breaking) {
                prefix = substr(prefix, 1, length(prefix) - 1)
            }
            paren = index(prefix, "(")
            kind = (paren > 0) ? substr(prefix, 1, paren - 1) : prefix

            r = 0
            if (breaking) {
                r = (major + 0 == 0) ? 2 : 3
            } else if (kind == "feat") {
                r = 2
            } else if (kind == "fix" || kind == "perf") {
                r = 1
            }
            if (r > rank) rank = r
        }
        END { print rank }
    ')

    case "$rank" in
        3) printf '%d.0.0\n' "$((major + 1))" ;;
        2) printf '%d.%d.0\n' "$major" "$((minor + 1))" ;;
        1) printf '%d.%d.%d\n' "$major" "$minor" "$((patch + 1))" ;;
        0)
            printf 'Nothing releasable since %s: no feat, fix, perf or breaking commit.\n' "$last_tag" >&2
            exit 1
            ;;
    esac
}

cmd_notes() {
    awk '
        {
            sub(/\r$/, "")
            if ($0 == "") next
            if ($0 ~ /^feat(\([a-z0-9][a-z0-9 ,.\/-]*\))?!?: /) {
                feats[++nf] = $0
            } else if ($0 ~ /^(fix|perf)(\([a-z0-9][a-z0-9 ,.\/-]*\))?!?: /) {
                fixes[++nx] = $0
            } else {
                other[++no] = $0
            }
        }
        END {
            if (nf == 0 && nx == 0 && no == 0) {
                print "Initial source release."
                exit 0
            }
            printed = 0
            if (nf > 0) {
                print "## Features"
                print ""
                for (i = 1; i <= nf; i++) print "- " feats[i]
                printed = 1
            }
            if (nx > 0) {
                if (printed) print ""
                print "## Fixes"
                print ""
                for (i = 1; i <= nx; i++) print "- " fixes[i]
                printed = 1
            }
            if (no > 0) {
                if (printed) print ""
                print "## Other changes"
                print ""
                for (i = 1; i <= no; i++) print "- " other[i]
            }
        }
    '
}

cmd_app_version() {
    dir=${1:-.}
    if [ -n "${VERSION:-}" ]; then
        if ! is_semver "$VERSION"; then
            printf 'Invalid VERSION %s: expected MAJOR.MINOR.PATCH\n' "$VERSION" >&2
            exit 1
        fi
        printf '%s\n' "$VERSION"
        return 0
    fi

    # 1. Source zip exported by GitHub: Git substitutes build/VERSION via export-subst.
    vfile="$dir/build/VERSION"
    if [ -f "$vfile" ]; then
        raw=$(head -n 1 "$vfile" | tr -d '\r')
        case "$raw" in
            \$Format:*) ;;
            *)
                ver=$(printf '%s\n' "$raw" | awk '
                    {
                        n = split($0, parts, ",")
                        for (i = 1; i <= n; i++) {
                            gsub(/^[ \t]+|[ \t]+$/, "", parts[i])
                            if (parts[i] ~ /^tag: v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$/) {
                                sub(/^tag: v/, "", parts[i])
                                print parts[i]
                                exit 0
                            }
                        }
                    }
                ')
                if [ -n "$ver" ]; then
                    printf '%s\n' "$ver"
                    return 0
                fi
                ;;
        esac
    fi

    # 2. Git checkout: read the latest reachable v* release tag.
    if command -v git >/dev/null 2>&1; then
        tag=$(git -C "$dir" describe --tags --match 'v[0-9]*.[0-9]*.[0-9]*' --abbrev=0 2>/dev/null || true)
        if [ -n "$tag" ]; then
            if ver=$(parse_tag "$tag"); then
                printf '%s\n' "$ver"
                return 0
            fi
        fi
    fi

    # 3. Before the first release tag exists.
    printf '0.0.0\n'
}

if [ "$#" -lt 1 ]; then
    printf 'Usage: release.sh <next|notes|app-version> ...\n' >&2
    exit 2
fi

sub=$1
shift
case "$sub" in
    next) cmd_next "$@" ;;
    notes) cmd_notes "$@" ;;
    app-version) cmd_app_version "$@" ;;
    *)
        printf 'Unknown command: %s\n' "$sub" >&2
        exit 2
        ;;
esac
