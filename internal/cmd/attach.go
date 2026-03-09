package cmd

import (
	"fmt"
	"os"

	"github.com/swarmhq/claudebox/internal/docker"
)

// AttachCommand resumes a Claude session in the container.
func AttachCommand(cmd docker.Commander) int {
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
	args = append(args, name, "claude", "--resume")
	return cmd.RunInteractive("docker", args...)
}
