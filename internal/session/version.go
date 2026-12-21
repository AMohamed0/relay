package session

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"regexp"
	"time"
)

// versionTime bounds how long a program is given to say its version.
const versionTime = 5 * time.Second

// versionPattern is a version as programs print it: digits and dots.
var versionPattern = regexp.MustCompile(`\d+(?:\.\d+)+`)

// Version asks a provider's program which version it is, through its own
// --version flag, which only prints it: "2.1.353" of "2.1.353 (Claude
// Code)", "0.179.0" of "codex-cli 0.179.0".
func Version(ctx context.Context, executable string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, versionTime)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "--version")
	// Something the program left running cannot hold the answer up.
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return ParseVersion(out)
}

// ParseVersion finds the version in what a program printed for --version.
func ParseVersion(out []byte) (string, error) {
	line, _, _ := bytes.Cut(bytes.TrimSpace(out), []byte("\n"))
	version := versionPattern.Find(line)
	if version == nil {
		return "", errors.New("session: the program printed no version")
	}
	return string(version), nil
}

// ToolVersion is the version of a provider's program as installed now.
func (l *Launcher) ToolVersion(ctx context.Context, provider string) (string, error) {
	program, known := programs[provider]
	if !known {
		return "", errors.New("session: no provider named " + provider)
	}
	executable, err := l.Executable(program)
	if err != nil {
		return "", err
	}
	return Version(ctx, executable)
}
