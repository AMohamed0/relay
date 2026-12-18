#!/bin/sh
# Install a verified Apple Silicon release. Keep the old app until the new
# bundle has passed all checks and can be moved into place on the same volume.
set -eu

fail() {
    printf 'Relay: %s\n' "$1" >&2
    exit 1
}

download() {
    curl -fsSL --proto '=https' --retry 2 -o "$2" "$1"
}

resolve_latest() {
    url=$(curl -fsSLI --proto '=https' --retry 2 -o /dev/null -w '%{url_effective}' \
        https://github.com/AMohamed0/relay/releases/latest)
    case "$url" in
        https://github.com/AMohamed0/relay/releases/tag/v*)
            printf '%s\n' "${url##*/}"
            ;;
        *)
            fail "Could not resolve the latest release."
            ;;
    esac
}

is_relay() {
    [ ! -L "$1" ] &&
        [ "$(plutil -extract CFBundleIdentifier raw "$1/Contents/Info.plist")" = com.amohamed0.relay ]
}

matches_release() {
    [ -x "$1/Contents/MacOS/Relay" ] &&
        [ -x "$1/Contents/Helpers/relay" ] &&
        [ "$(plutil -extract CFBundleShortVersionString raw "$1/Contents/Info.plist")" = "$version" ] &&
        codesign --verify --deep --strict "$1"
}

cleanup() {
    if [ -d "$stage/previous" ] && [ ! -e "$app" ]; then
        mv "$stage/previous" "$app" || fail "Previous app saved at $stage/previous"
    fi
    rm -rf "${stage:?}"
}

install_relay() {
    [ "$(uname -s)" = Darwin ] && [ "$(uname -m)" = arm64 ] ||
        fail "Requires macOS on Apple Silicon."

    dir=${RELAY_INSTALL_DIR:-/Applications}
    case "$dir" in
        /*) ;;
        *) dir=$PWD/$dir ;;
    esac
    mkdir -p "$dir"
    app=$dir/Relay.app
    stage=$(mktemp -d "$dir/.relay.XXXXXXXX")
    trap cleanup EXIT
    trap 'exit 1' HUP INT TERM
    cd "$stage"

    tag=${RELAY_VERSION:-}
    if [ -z "$tag" ]; then
        tag=$(resolve_latest)
    fi
    version=${tag#v}
    case "$version" in
        *[!0-9.]*) fail "Expected a version like 0.2.0 or v0.2.0." ;;
    esac
    printf '%s\n' "$version" | grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$' ||
        fail "Expected a version like 0.2.0 or v0.2.0."
    tag=v$version
    if [ -e "$app" ] || [ -L "$app" ]; then
        is_relay "$app" || fail "Refusing to replace an unrelated app or symlink at $app."
        if matches_release "$app"; then
            printf 'Relay %s is already installed at %s\n' "$tag" "$app"
            return
        fi
    fi

    archive=Relay-$tag-darwin-arm64.zip
    base=https://github.com/AMohamed0/relay/releases/download/$tag
    download "$base/$archive" "$archive" || fail "No archive available for $tag. Check the release or build from source."
    download "$base/checksums.txt" checksums.txt
    # Only check this archive, never other paths supplied by the manifest.
    awk -v file="$archive" '
        NF == 2 && $2 == file && length($1) == 64 && $1 ~ /^[[:xdigit:]]+$/ {
            print $1 "  " file
            count++
        }
        END { if (count != 1) exit 1 }
    ' checksums.txt > expected || fail "Missing or ambiguous checksum for $archive."
    shasum -a 256 -c expected
    ditto -x -k "$archive" unpacked
    if ! is_relay unpacked/Relay.app || ! matches_release unpacked/Relay.app; then
        fail "The downloaded app did not pass validation."
    fi

    if [ -e "$app" ]; then
        mv "$app" "$stage/previous"
    fi
    mv unpacked/Relay.app "$app"
    printf 'Installed Relay %s at %s\n' "$tag" "$app"
}

install_relay
