package cmd

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"kentra.io/claudebox/internal/docker"
)

// GuardCommand checks for active Claude sessions and prompts for confirmation
// before proceeding. Returns 0 if safe to proceed, 1 if user declines or on error.
// Pass force=true to skip the prompt. An optional io.Reader can be passed for
// testing; defaults to os.Stdin.
func GuardCommand(cmd docker.Commander, force bool, stdin ...io.Reader) int {
	active, err := docker.HasActiveSessions(cmd)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to check active sessions: %v\n", err)
		return 1
	}

	if len(active) == 0 {
		return 0
	}

	fmt.Fprintf(os.Stderr, "Active Claude sessions detected:\n")
	for _, c := range active {
		fmt.Fprintf(os.Stderr, "  %s (%s, worktree: %s)\n", c.Name, c.ProjectPath, c.Worktree)
	}

	if force {
		fmt.Fprintf(os.Stderr, "Proceeding (--force).\n")
		return 0
	}

	fmt.Fprintf(os.Stderr, "This operation will terminate these sessions. Proceed? [y/N]: ")

	r := io.Reader(os.Stdin)
	if len(stdin) > 0 && stdin[0] != nil {
		r = stdin[0]
	}

	response, _ := bufio.NewReader(r).ReadString('\n')
	response = strings.TrimSpace(strings.ToLower(response))
	if response == "y" {
		return 0
	}

	fmt.Fprintln(os.Stderr, "Aborted.")
	return 1
}
