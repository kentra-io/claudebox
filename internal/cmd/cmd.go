package cmd

import (
	"fmt"
	"os"

	"kentra.io/claudebox/internal/naming"
)

// currentContainerName returns the container name for the current working directory
// and worktree, printing an error to stderr on failure.
func currentContainerName() (string, error) {
	projectPath, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("cannot determine working directory: %w", err)
	}
	worktree := naming.DetectWorktree()
	return naming.ContainerName(projectPath, worktree), nil
}

// termEnvArgs returns docker exec "-e" flags that forward the host's terminal
// environment into the container. TERM_PROGRAM and LC_TERMINAL are critical —
// Claude Code (via Ink) checks these to detect the terminal emulator and enable
// the Kitty keyboard protocol, which is required for Ctrl+Enter / Shift+Enter.
// An optional getenv function can be passed for testing; defaults to os.Getenv.
func termEnvArgs(getenv ...func(string) string) []string {
	lookup := os.Getenv
	if len(getenv) > 0 && getenv[0] != nil {
		lookup = getenv[0]
	}
	var args []string
	for _, key := range []string{"TERM", "COLORTERM", "TERM_PROGRAM", "LC_TERMINAL"} {
		if v := lookup(key); v != "" {
			args = append(args, "-e", key+"="+v)
		}
	}
	return args
}
