package cmd

import (
	"fmt"
	"os"

	"kentra.io/claudebox/internal/docker"
)

// LoginCommand provisions credentials into the running container.
// If the host token is expired or missing, it runs "claude auth login"
// interactively on the host, then provisions the fresh token.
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
		fmt.Println("Credentials expired or missing. Launching claude auth login...")
		fmt.Println("Note: code entry is not supported here. If the browser doesn't open, run 'claude auth login' directly in your terminal or run 'claude' and execute '/login' inside the claude session.")
		exitCode := cmd.RunInteractive("claude", "auth", "login")
		if exitCode != 0 {
			fmt.Fprintf(os.Stderr, "claude auth login failed\n")
			return 1
		}
		// Verify login succeeded
		if !docker.CheckAuthStatus(cmd) {
			fmt.Fprintf(os.Stderr, "Authentication still invalid after login. If you authenticated in a different browser profile, run 'claude auth login' directly in your terminal, then re-run 'cb login'.\n")
			return 1
		}
	}

	// Provision credentials into the container
	if err := docker.ProvisionKeychainCredentials(cmd, name); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to provision credentials: %v\n", err)
		return 1
	}

	fmt.Println("Credentials provisioned into container")
	return 0
}
