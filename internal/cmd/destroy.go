package cmd

import (
	"fmt"
	"os"

	"github.com/swarmhq/claudebox/internal/docker"
)

// DestroyCommand removes a claudebox container.
// If target is empty, destroys the container for the current project.
func DestroyCommand(cmd docker.Commander, target string) int {
	name := target
	if name == "" {
		var err error
		name, err = currentContainerName()
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			return 1
		}
	}

	if err := docker.DestroyContainer(cmd, name); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to destroy container %s. It may not exist.\n", name)
		return 1
	}

	fmt.Printf("Destroyed %s\n", name)
	return 0
}
