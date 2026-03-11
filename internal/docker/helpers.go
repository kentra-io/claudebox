package docker

import "fmt"

// runDocker runs a docker command and returns an error if it fails or exits non-zero.
func runDocker(cmd Commander, args ...string) error {
	_, stderr, exitCode, err := cmd.Run("docker", args...)
	if err != nil {
		return fmt.Errorf("docker %s: %w", args[0], err)
	}
	if exitCode != 0 {
		return fmt.Errorf("docker %s exited %d: %s", args[0], exitCode, stderr)
	}
	return nil
}

// runDockerWithInput runs a docker command with stdin input and returns an error if it fails or exits non-zero.
func runDockerWithInput(cmd Commander, input string, args ...string) error {
	_, stderr, exitCode, err := cmd.RunWithInput("docker", input, args...)
	if err != nil {
		return fmt.Errorf("docker %s: %w", args[0], err)
	}
	if exitCode != 0 {
		return fmt.Errorf("docker %s exited %d: %s", args[0], exitCode, stderr)
	}
	return nil
}
