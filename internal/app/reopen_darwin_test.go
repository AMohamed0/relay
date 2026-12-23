package app

import (
	"testing"

	"github.com/AMohamed0/relay/internal/terminal"
)

func TestReopenOnlyAnInstalledHost(t *testing.T) {
	const dir = "/Applications/Relay.app"
	const dev = "/work/bin/Relay.app/Contents/MacOS/Relay"
	dirs := []string{dir}
	live := []terminal.Terminal{{State: terminal.StateLive, Argv: []string{dir + "/Contents/Helpers/relay", "host", "claude"}}}
	if got := installedHost(dev, dirs, live); got != dir {
		t.Fatalf("reopen %q", got)
	}
	if got := installedHost(dir+"/Contents/MacOS/Relay", dirs, live); got != "" {
		t.Fatal("relaunch loop")
	}
	live[0].State = terminal.StateFinished
	if installedHost(dev, dirs, live) != "" {
		t.Fatal("finished session triggered relaunch")
	}
	live[0].State = terminal.StateLive
	live[0].Argv[0] = "/tmp/Relay.app/Contents/Helpers/relay"
	if installedHost(dev, dirs, live) != "" {
		t.Fatal("arbitrary terminal chose an app")
	}
}
