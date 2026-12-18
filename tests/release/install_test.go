package release

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Exercise the whole installer on both Linux and macOS. Keep shasum real,
// replace the network and the Mac-only tools, and use a private destination.
func TestInstall(t *testing.T) {
	const archive = "Relay-v0.2.0-darwin-arm64.zip"
	dir := t.TempDir()
	dest := filepath.Join(dir, "My Apps")
	app := filepath.Join(dest, "Relay.app")
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	stub := func(name, body string) {
		write(filepath.Join(dir, name), "#!/bin/sh\nset -eu\n"+body)
	}
	stub("uname", `case "$1" in
		-s) echo "${OS:-Darwin}" ;;
		-m) echo "${ARCH:-arm64}" ;;
		*) exit 1 ;;
	esac`)
	stub("curl", `out=""
		url=""
		while [ "$#" -gt 0 ]; do
			case "$1" in
				-o) out="$2"; shift 2 ;;
				-w|--proto|--retry) shift 2 ;;
				-*) shift ;;
				*) url="$1"; shift ;;
			esac
		done
		echo "$url" >> "$ROOT/downloads"
		base=https://github.com/AMohamed0/relay/releases/download/v0.2.0
		case "$url" in
			https://github.com/AMohamed0/relay/releases/latest) echo https://github.com/AMohamed0/relay/releases/tag/v0.2.0 ;;
			"$base/$ARCHIVE") printf bundle > "$out" ;;
			"$base/checksums.txt") cp "$ROOT/checksums.txt" "$out" ;;
			*) exit 1 ;;
		esac`)
	stub("plutil", `case "$2" in
		CFBundleShortVersionString) cat "$4" ;;
		CFBundleIdentifier) echo com.amohamed0.relay ;;
		*) exit 1 ;;
	esac`)
	stub("ditto", `[ "$1 $2 $3" = "-x -k $ARCHIVE" ]
		touch "$ROOT/extracted"
		root="$4/Relay.app/Contents"
		mkdir -p "$root/MacOS" "$root/Helpers"
		echo 0.2.0 > "$root/Info.plist"
		touch "$root/MacOS/Relay" "$root/Helpers/relay"
		chmod +x "$root/MacOS/Relay" "$root/Helpers/relay"`)
	stub("codesign", `[ "$1 $2 $3" = "--verify --deep --strict" ] && [ -z "${INVALID:-}" ]`)
	stub("mv", `if [ -n "${FAIL_SWAP:-}" ] && [ "$1" = unpacked/Relay.app ]; then exit 1; fi
		exec /bin/mv "$@"`)

	checksum := fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte("bundle")), archive)
	manifest := filepath.Join(dir, "checksums.txt")
	downloads := filepath.Join(dir, "downloads")
	extracted := filepath.Join(dir, "extracted")
	run := func(success bool, version string, extra ...string) {
		t.Helper()
		cmd := exec.Command("sh", "../../scripts/install.sh")
		cmd.Env = append([]string{
			"PATH=" + dir + ":/usr/bin:/bin", "ROOT=" + dir, "ARCHIVE=" + archive,
			"RELAY_VERSION=" + version, "RELAY_INSTALL_DIR=" + dest,
		}, extra...)
		out, err := cmd.CombinedOutput()
		if (err == nil) != success {
			t.Fatalf("version %q, %v: %v\n%s", version, extra, err, out)
		}
		stages, err := filepath.Glob(filepath.Join(dest, ".relay.*"))
		if err != nil || len(stages) != 0 {
			t.Fatalf("installer left files behind: %q, %v", stages, err)
		}
	}
	absent := func(path string) {
		t.Helper()
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be absent, got %v", path, err)
		}
	}
	run(false, "", "OS=Linux")
	run(false, "", "ARCH=x86_64")
	run(false, "0.2.0/../other")
	run(false, "0.2.0\nother")
	absent(downloads)

	if err := os.MkdirAll(filepath.Join(app, "Contents"), 0o700); err != nil {
		t.Fatal(err)
	}
	plist := filepath.Join(app, "Contents/Info.plist")
	write(plist, "0.1.0")
	old := filepath.Join(app, "old")
	write(old, "keep")
	for _, bad := range []string{strings.Replace(checksum, archive, "other.zip", 1), checksum + checksum, strings.Repeat("0", 64) + "  " + archive} {
		write(manifest, bad)
		run(false, "0.2.0")
		absent(extracted)
	}
	write(manifest, checksum)
	run(false, "v0.2.0", "INVALID=1")
	run(false, "v0.2.0", "FAIL_SWAP=1")
	if _, err := os.Stat(old); err != nil {
		t.Fatalf("lost previous install on error: %v", err)
	}

	write(downloads, "")
	run(true, "")
	if got, err := os.ReadFile(plist); err != nil || strings.TrimSpace(string(got)) != "0.2.0" {
		t.Fatalf("installed version: %q, %v", got, err)
	}
	absent(old)
	if got, err := os.ReadFile(downloads); err != nil || !strings.Contains(string(got), "/releases/latest") {
		t.Fatalf("missing latest request: %q, %v", got, err)
	}
	if err := os.Remove(downloads); err != nil {
		t.Fatal(err)
	}
	run(true, "0.2.0")
	run(true, "v0.2.0")
	absent(downloads)
}
