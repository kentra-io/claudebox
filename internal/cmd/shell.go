package cmd

import (
	"fmt"
	"os"

	"github.com/swarmhq/claudebox/internal/docker"
)

// ShellCommand opens an interactive bash shell in the container.
func ShellCommand(cmd docker.Commander) int {
	name, err := currentContainerName()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}

	if !docker.IsRunning(cmd, name) {
		fmt.Fprintf(os.Stderr, "Container %s is not running. Run \"cb run\" first.\n", name)
		return 1
	}

	args := append([]string{"exec", "-it"}, termEnvArgs()...)
	args = append(args, name, "/bin/bash")
	return cmd.RunInteractive("docker", args...)
}
