package cmd

import (
	"fmt"
	"os"

	"kentra.io/claudebox/internal/docker"
)

// AttachCommand resumes a Claude session in the container.
// An optional getenv function can be passed for testing; defaults to os.Getenv.
func AttachCommand(cmd docker.Commander, getenv ...func(string) string) int {
	name, err := currentContainerName()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}

	if !docker.IsRunning(cmd, name) {
		fmt.Fprintf(os.Stderr, "Container %s is not running. Run \"cb run\" first.\n", name)
		return 1
	}

	args := append([]string{"exec", "-it"}, termEnvArgs(getenv...)...)
	args = append(args, name, "claude", "--resume")
	return cmd.RunInteractive("docker", args...)
}
