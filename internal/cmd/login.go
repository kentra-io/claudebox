package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"kentra.io/claudebox/internal/docker"
)

// LoginCommand provisions credentials into the running container.
// If the host token is expired or missing, it exec's into "claude auth login"
// (replacing the process for full TTY control), then re-invokes "cb login"
// to provision the fresh token.
func LoginCommand(cmd docker.Commander) int {
	name, err := currentContainerName()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}

	if !docker.IsRunning(cmd, name) {
		fmt.Fprintf(os.Stderr, "Container %s is not running. Run \"cb run\" first.\n", name)
		return 1
	}

	// Check if the host has valid (non-expired) credentials
	if !docker.CheckAuthStatus(cmd) {
		return execAuthLogin()
	}

	// Provision credentials into the container
	if err := docker.ProvisionKeychainCredentials(cmd, name); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to provision credentials: %v\n", err)
		return 1
	}

	fmt.Println("Credentials provisioned into container")
	return 0
}

// execAuthLogin replaces the current process with a shell that runs
// "claude auth login" followed by "cb login". syscall.Exec gives the
// Claude CLI full TTY ownership (required by its Ink-based TUI for
// code input). The recursive "cb login" will find valid creds and provision.
func execAuthLogin() int {
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cannot determine executable path: %v\n", err)
		return 1
	}

	claudeBin, err := exec.LookPath("claude")
	if err != nil {
		fmt.Fprintf(os.Stderr, "claude CLI not found in PATH: %v\n", err)
		return 1
	}

	fmt.Println("Credentials expired or missing. Launching claude auth login...")

	shell := "/bin/sh"
	script := fmt.Sprintf(`"%s" auth login && "%s" login`, claudeBin, self)

	return execSyscall(shell, []string{"sh", "-c", script}, os.Environ())
}

// execSyscall is the default implementation that replaces the process.
// Tests override this via the function variable.
var execSyscall = func(path string, args []string, env []string) int {
	err := syscall.Exec(path, args, env)
	// syscall.Exec only returns on error
	fmt.Fprintf(os.Stderr, "exec failed: %v\n", err)
	return 1
}
