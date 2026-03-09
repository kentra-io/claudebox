package cmd

import (
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/swarmhq/claudebox/internal/docker"
)

// ListCommand lists all claudebox-managed containers.
func ListCommand(cmd docker.Commander) int {
	containers, err := docker.ListContainers(cmd)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to list containers: %v\n", err)
		return 1
	}

	if len(containers) == 0 {
		fmt.Println("No claudebox containers found.")
		return 0
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tSTATUS\tPROJECT\tWORKTREE")
	for _, c := range containers {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", c.Name, c.Status, c.ProjectPath, c.Worktree)
	}
	w.Flush()

	return 0
}
