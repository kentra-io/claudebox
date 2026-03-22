package cmd

import (
	"fmt"
	"io"
	"os"
	"text/tabwriter"

	"kentra.io/claudebox/internal/docker"
)

// ListCommand lists all claudebox-managed containers.
// An optional io.Writer can be passed for output; defaults to os.Stdout.
func ListCommand(cmd docker.Commander, out ...io.Writer) int {
	w := io.Writer(os.Stdout)
	if len(out) > 0 && out[0] != nil {
		w = out[0]
	}

	containers, err := docker.ListContainers(cmd)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to list containers: %v\n", err)
		return 1
	}

	if len(containers) == 0 {
		fmt.Fprintln(w, "No claudebox containers found.")
		return 0
	}

	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tSTATUS\tPROJECT\tWORKTREE")
	for _, c := range containers {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", c.Name, c.Status, c.ProjectPath, c.Worktree)
	}
	if err := tw.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "failed to write output: %v\n", err)
		return 1
	}

	return 0
}
