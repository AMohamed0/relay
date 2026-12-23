package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/AMohamed0/relay/internal/terminal"
)

// Only offer to replace a known installation. A terminal's arguments must
// never get to choose an executable to launch or a destination to overwrite.
func installedHost(self string, candidates []string, live []terminal.Terminal) string {
	for _, dir := range candidates {
		for _, t := range live {
			if t.Live() && len(t.Argv) >= 2 && t.Argv[1] == "host" && t.Argv[0] == filepath.Join(dir, "Contents/Helpers/relay") {
				if self == filepath.Join(dir, "Contents/MacOS/Relay") {
					return ""
				}
				return dir
			}
		}
	}
	return ""
}

// A live host authenticates its window by executable path. Resolve this
// before migrating the database, so opening the old copy remains possible.
func reopenInstalled(home, support string) (bool, error) {
	self, err := os.Executable()
	if err != nil || !strings.HasSuffix(self, ".app/Contents/MacOS/Relay") {
		return false, nil
	}
	dirs := []string{"/Applications/Relay.app", filepath.Join(home, "Applications/Relay.app")}
	for _, dir := range dirs {
		if self == filepath.Join(dir, "Contents/MacOS/Relay") {
			return false, nil
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	core, err := terminal.Dial(ctx, terminal.Runtime{Dir: filepath.Join(support, "core")}.Socket())
	if err != nil {
		return false, nil
	}
	live, err := core.List(ctx, nil)
	core.Close()
	if err != nil {
		return false, nil
	}
	dest := installedHost(self, dirs, live)
	if dest == "" {
		return false, nil
	}
	info, err := os.Lstat(dest)
	if err != nil {
		return true, err
	}
	if !info.IsDir() {
		return true, errors.New("the installed app is not a directory")
	}
	id, err := exec.Command("/usr/bin/plutil", "-extract", "CFBundleIdentifier", "raw", "-expect", "string", filepath.Join(dest, "Contents/Info.plist")).Output()
	if err != nil || strings.TrimSpace(string(id)) != "com.amohamed0.relay" {
		return true, errors.New("the destination is not a Relay installation")
	}
	source := filepath.Dir(filepath.Dir(filepath.Dir(self)))
	answer, err := exec.Command("/usr/bin/osascript", "-e", `on run argv
 activate
 set locationName to item 1 of argv
 set sourceName to item 2 of argv
 try
 set choice to display dialog ("Your open conversations use " & locationName & "." & return & return & "Open the installed copy or replace it with this build:" & return & sourceName) with title "Reopen Relay conversations" buttons {"Cancel", "Open Installed", "Install This Build"} default button "Open Installed"
 return button returned of choice
 on error number -128
 return "Cancel"
 end try
end run`, dest, source).Output()
	if err != nil {
		return true, err
	}
	switch strings.TrimSpace(string(answer)) {
	case "Cancel":
		return true, nil
	case "Install This Build":
		if err := replaceBundle(source, dest); err != nil {
			return true, err
		}
	case "Open Installed":
	default:
		return true, errors.New("unknown Relay launch choice")
	}
	return true, exec.Command("/usr/bin/open", dest).Run()
}

// Stage on the destination volume. Never edit a running helper in place.
func replaceBundle(source, dest string) error {
	stage, err := os.MkdirTemp(filepath.Dir(dest), ".relay-install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	next := filepath.Join(stage, "Relay.app")
	if err := exec.Command("/usr/bin/ditto", source, next).Run(); err != nil {
		return err
	}
	if out, err := exec.Command("/usr/bin/codesign", "--verify", "--deep", "--strict", next).CombinedOutput(); err != nil {
		return fmt.Errorf("verify Relay: %w: %s", err, out)
	}
	return unix.RenamexNp(next, dest, unix.RENAME_SWAP)
}
