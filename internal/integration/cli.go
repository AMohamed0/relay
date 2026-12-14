package integration

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// cli uses subscription sign-in only. Run outside the repo with a clean
// environment and send content on stdin, away from process listings.
func (p *Preferences) cli(ctx context.Context, provider, prompt string) string {
	var args []string
	switch provider {
	case "claude":
		args = []string{"--print", "--model", "haiku", "--safe-mode", "--restricted", "--tools", "", "--strict-mcp-config", "--no-session-persistence"}
	case "codex":
		args = []string{"exec", "--ephemeral", "--ignore-user-config", "--skip-git-repo-check", "--sandbox", "read-only",
			"--disable", "shell_tool", "--disable", "hooks", "--disable", "apps", "--disable", "plugins", "--disable", "multi_agent", "--disable", "image_generation",
			"-c", `web_search="disabled"`, "-c", `model_reasoning_effort="low"`, "-"}
	default:
		return ""
	}
	program, err := p.executable(provider)
	if err != nil {
		return ""
	}
	dir, err := os.MkdirTemp("", "relay-helper-*")
	if err != nil {
		return ""
	}
	defer os.RemoveAll(dir)
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + filepath.Dir(program) + string(os.PathListSeparator) + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "TMPDIR=" + dir, "LANG=en_US.UTF-8"}
	cmd.Stdin = strings.NewReader(prompt)
	cmd.WaitDelay = time.Second
	data, err := Output(cmd, 16384)
	if err != nil {
		return ""
	}
	return string(data)
}

// Output caps the bytes retained from a one-shot service command.
func Output(cmd *exec.Cmd, maxBytes int) ([]byte, error) {
	output := limitedOutput{maxBytes: maxBytes}
	cmd.Stdout = &output
	err := cmd.Run()
	return output.buf.Bytes(), err
}

type limitedOutput struct {
	buf      bytes.Buffer
	maxBytes int
}

func (o *limitedOutput) Write(b []byte) (int, error) {
	if len(b)+o.buf.Len() > o.maxBytes {
		return 0, errors.New("helper output too large")
	}
	return o.buf.Write(b)
}
